package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/open-mexico/mcp-mexico/internal/client"
)

const (
	dkan1PackageListLimit = 500
)

// flexInt decodes JSON integers or quoted numeric strings (DKAN 2 often encodes counts as strings).
type flexInt int

func (f *flexInt) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = 0
		return nil
	}
	var n int
	if err := json.Unmarshal(trimmed, &n); err == nil {
		*f = flexInt(n)
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			*f = 0
			return nil
		}
		parsed, err := strconv.Atoi(s)
		if err != nil {
			return fmt.Errorf("invalid integer string %q: %w", s, err)
		}
		*f = flexInt(parsed)
		return nil
	}
	return fmt.Errorf("invalid flexInt value: %s", string(trimmed))
}

// --- DKAN 2 (API v1) models ---

type dkan2SearchResponse struct {
	Total   flexInt             `json:"total"`
	Results dkan2OrderedResults `json:"results"`
}

// dkan2OrderedResults preserves JSON object key order returned by /api/1/search
// and also accepts PHP's empty array encoding ([]).
type dkan2OrderedResults []dkan2Dataset

func (r *dkan2OrderedResults) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*r = nil
		return nil
	}
	if trimmed[0] == '[' {
		var list []dkan2Dataset
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return err
		}
		*r = list
		return nil
	}
	if trimmed[0] != '{' {
		return fmt.Errorf("dkan2 results must be object or array")
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return fmt.Errorf("expected object start token for dkan2 results")
	}

	out := make([]dkan2Dataset, 0)
	for dec.More() {
		if _, err := dec.Token(); err != nil { // key token
			return err
		}
		var ds dkan2Dataset
		if err := dec.Decode(&ds); err != nil {
			return err
		}
		out = append(out, ds)
	}
	if _, err := dec.Token(); err != nil { // closing '}'
		return err
	}
	*r = out
	return nil
}

type dkan2Dataset struct {
	Identifier   string              `json:"identifier"`
	Title        string              `json:"title"`
	Description  string              `json:"description"`
	Issued       string              `json:"issued"`
	Modified     string              `json:"modified"`
	License      string              `json:"license"`
	Publisher    *dkan2Publisher     `json:"publisher"`
	Keyword      []dkan2Keyword      `json:"keyword"`
	Distribution []dkan2Distribution `json:"distribution"`
}

type dkan2Publisher struct {
	Name string
}

func (p *dkan2Publisher) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var raw struct {
		Name string `json:"name"`
		Data *struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}
	if raw.Data != nil && strings.TrimSpace(raw.Data.Name) != "" {
		p.Name = raw.Data.Name
		return nil
	}
	p.Name = raw.Name
	return nil
}

type dkan2Keyword string

func (k *dkan2Keyword) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*k = ""
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		*k = dkan2Keyword(s)
		return nil
	}
	var wrapped struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(trimmed, &wrapped); err != nil {
		return err
	}
	*k = dkan2Keyword(wrapped.Data)
	return nil
}

type dkan2Distribution struct {
	Identifier  string
	Title       string
	Description string
	Format      string
	MediaType   string
	DownloadURL string
	AccessURL   string
}

func (d *dkan2Distribution) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	type flatDist struct {
		Identifier  string `json:"identifier"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Format      string `json:"format"`
		MediaType   string `json:"mediaType"`
		DownloadURL string `json:"downloadURL"`
		AccessURL   string `json:"accessURL"`
	}
	var wrapped struct {
		flatDist
		Data *flatDist `json:"data"`
	}
	if err := json.Unmarshal(trimmed, &wrapped); err != nil {
		return err
	}
	if wrapped.Data != nil {
		d.Identifier = firstNonEmpty(wrapped.Identifier, wrapped.Data.Identifier)
		d.Title = wrapped.Data.Title
		d.Description = wrapped.Data.Description
		d.Format = wrapped.Data.Format
		d.MediaType = wrapped.Data.MediaType
		d.DownloadURL = wrapped.Data.DownloadURL
		d.AccessURL = wrapped.Data.AccessURL
		return nil
	}
	d.Identifier = wrapped.Identifier
	d.Title = wrapped.Title
	d.Description = wrapped.Description
	d.Format = wrapped.Format
	d.MediaType = wrapped.MediaType
	d.DownloadURL = wrapped.DownloadURL
	d.AccessURL = wrapped.AccessURL
	return nil
}

type dkan2DatastoreResponse struct {
	Count   flexInt              `json:"count"`
	Results []map[string]any     `json:"results"`
	Schema  dkan2DatastoreSchema `json:"schema"`
}

// dkan2DatastoreSchema extracts field names in declaration order from schema.<distID>.fields.
type dkan2DatastoreSchema struct {
	Fields []string
}

func (s *dkan2DatastoreSchema) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || trimmed[0] != '{' {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil
	}
	if !dec.More() {
		return nil
	}
	// Read the first distribution schema key.
	if _, err := dec.Token(); err != nil {
		return err
	}
	var distRaw json.RawMessage
	if err := dec.Decode(&distRaw); err != nil {
		return err
	}
	fields, err := extractOrderedObjectKeys(distRaw, "fields")
	if err != nil {
		return err
	}
	s.Fields = fields
	return nil
}

func extractOrderedObjectKeys(raw []byte, targetKey string) ([]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := kTok.(string)
		if !ok {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, err
			}
			continue
		}
		if key != targetKey {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, err
			}
			continue
		}
		var nested json.RawMessage
		if err := dec.Decode(&nested); err != nil {
			return nil, err
		}
		nt := bytes.TrimSpace(nested)
		if len(nt) == 0 || nt[0] != '{' {
			return nil, nil
		}
		ndec := json.NewDecoder(bytes.NewReader(nt))
		if _, err := ndec.Token(); err != nil {
			return nil, err
		}
		var keys []string
		for ndec.More() {
			ftok, err := ndec.Token()
			if err != nil {
				return nil, err
			}
			if fname, ok := ftok.(string); ok {
				keys = append(keys, fname)
			}
			var skip json.RawMessage
			if err := ndec.Decode(&skip); err != nil {
				return nil, err
			}
		}
		return keys, nil
	}
	return nil, nil
}

func mapDKAN2Sort(sortExpr string) (field, order string) {
	trimmed := strings.TrimSpace(sortExpr)
	if trimmed == "" {
		return "", ""
	}
	firstClause := strings.TrimSpace(strings.Split(trimmed, ",")[0])
	tokens := strings.Fields(firstClause)
	if len(tokens) == 0 {
		return "", ""
	}
	order = "desc"
	if len(tokens) >= 2 && strings.EqualFold(tokens[1], "asc") {
		order = "asc"
	}
	switch strings.ToLower(tokens[0]) {
	case "metadata_modified":
		return "modified", order
	case "metadata_created":
		return "issued", order
	case "title", "name":
		return "title", order
	default:
		return "", ""
	}
}

func buildDKAN2SearchURL(baseURL, query, org, tag string, page, pageSize int, sortExpr string) string {
	params := url.Values{}
	if query != "" {
		params.Set("fulltext", query)
	}
	if org != "" {
		params.Set("publisher__name", org)
	}
	if tag != "" {
		params.Set("keyword", tag)
	}
	sortField, sortOrder := mapDKAN2Sort(sortExpr)
	// Puebla Estatal returns "results": [] when both fulltext and sort are omitted.
	if query == "" && sortField == "" {
		sortField = "modified"
		sortOrder = "desc"
	}
	if sortField != "" {
		params.Set("sort", sortField)
		params.Set("sort-order", sortOrder)
	}
	params.Set("page", strconv.Itoa(page))
	params.Set("page-size", strconv.Itoa(pageSize))
	return baseURL + "/api/1/search?" + params.Encode()
}

func (p *DataMXProvider) fetchDKAN2SearchPage(ctx context.Context, portal CKANPortal, query, org, tag string, page, pageSize int, sortExpr string) (dkan2SearchResponse, error) {
	endpoint := buildDKAN2SearchURL(portal.BaseURL, query, org, tag, page, pageSize, sortExpr)
	var resp dkan2SearchResponse
	if _, err := p.httpClient.GetJSONConditional(ctx, endpoint, &resp, nil); err != nil {
		return dkan2SearchResponse{}, err
	}
	return resp, nil
}

// searchDKAN2Portal implements catalogAdapter.Search for DKAN 2.x portals.
func (a *dkan2Adapter) Search(ctx context.Context, portal CKANPortal, params searchParams) (int, []DatasetSummary, *SearchFacets, error) {
	return a.p.searchDKAN2Portal(ctx, portal, params)
}

func (a *dkan2Adapter) GetDataset(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
	return a.p.fetchDKAN2Dataset(ctx, portal, id)
}

func (a *dkan2Adapter) GetResource(ctx context.Context, portal CKANPortal, resID string) (ckanResource, bool, error) {
	return a.p.fetchDKAN2Resource(ctx, portal, resID)
}

func (a *dkan2Adapter) QueryDatastore(ctx context.Context, portal CKANPortal, res ckanResource, q datastoreQuery) (datastorePage, bool, error) {
	params := url.Values{}
	params.Set("limit", strconv.Itoa(q.Limit))
	params.Set("offset", strconv.Itoa(q.Offset))
	for _, f := range q.Fields {
		params.Add("properties[]", f)
	}
	if len(q.Filters) > 0 {
		keys := make([]string, 0, len(q.Filters))
		for k := range q.Filters {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for i, k := range keys {
			prefix := fmt.Sprintf("conditions[%d]", i)
			params.Set(prefix+"[property]", k)
			params.Set(prefix+"[value]", q.Filters[k])
			params.Set(prefix+"[operator]", "=")
		}
	}
	if q.SortExpr != "" {
		first := strings.TrimSpace(strings.Split(q.SortExpr, ",")[0])
		if toks := strings.Fields(first); len(toks) > 0 {
			order := "asc"
			if len(toks) >= 2 && strings.EqualFold(toks[1], "desc") {
				order = "desc"
			}
			params.Set("sorts[0][property]", toks[0])
			params.Set("sorts[0][order]", order)
		}
	}
	endpoint := portal.BaseURL + "/api/1/datastore/query/" + url.PathEscape(res.ID) + "?" + params.Encode()

	var resp dkan2DatastoreResponse
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &resp, nil); err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && (httpErr.StatusCode == http.StatusNotFound || httpErr.StatusCode == http.StatusBadRequest) {
			return datastorePage{}, false, nil
		}
		if errors.Is(err, client.ErrInvalidJSON) {
			return datastorePage{}, false, nil
		}
		return datastorePage{}, true, err
	}

	rawCols := resp.Schema.Fields
	if len(rawCols) == 0 && len(resp.Results) > 0 {
		for k := range resp.Results[0] {
			rawCols = append(rawCols, k)
		}
		slices.Sort(rawCols)
	}
	if len(q.Fields) > 0 && len(rawCols) > 0 {
		rawCols = filterRequestedColumns(rawCols, q.Fields)
	}

	var notices []string
	if q.Query != "" {
		notices = append(notices, "El filtro 'consulta' no es compatible con el DataStore de DKAN 2 y se omitió.")
	}
	if q.Distinct {
		notices = append(notices, "El parámetro 'distintos' se aplicó sobre la página devuelta en DKAN 2.")
	}

	return datastorePage{
		RawColumns: rawCols,
		Records:    resp.Results,
		Total:      int(resp.Count),
		Notices:    notices,
	}, true, nil
}

func (p *DataMXProvider) searchDKAN2Portal(ctx context.Context, portal CKANPortal, params searchParams) (int, []DatasetSummary, *SearchFacets, error) {
	query, org, tag, limit, start, sortExpr := params.Query, params.Org, params.Tag, params.Limit, params.Start, params.SortExpr
	hasLocalFilter := params.Format != "" || params.ModifiedFrom != "" || params.ModifiedTo != ""
	var (
		total int
		items []dkan2Dataset
	)

	if hasLocalFilter {
		resp, err := p.fetchDKAN2SearchPage(ctx, portal, query, org, tag, 1, maxSearchLimit, sortExpr)
		if err != nil {
			return 0, nil, nil, err
		}
		filtered := make([]dkan2Dataset, 0, len(resp.Results))
		for _, ds := range resp.Results {
			pkg := dkan2ToPackage(ds)
			if !matchesExtraPackageFilters(pkg, params.Format, params.ModifiedFrom, params.ModifiedTo) {
				continue
			}
			filtered = append(filtered, ds)
		}
		total = len(filtered)
		if start < len(filtered) {
			end := min(start+limit, len(filtered))
			items = filtered[start:end]
		}
	} else {
		switch {
		case start%limit == 0:
			page := (start / limit) + 1
			resp, err := p.fetchDKAN2SearchPage(ctx, portal, query, org, tag, page, limit, sortExpr)
			if err != nil {
				return 0, nil, nil, err
			}
			total = int(resp.Total)
			items = resp.Results
		case start+limit <= maxSearchLimit:
			resp, err := p.fetchDKAN2SearchPage(ctx, portal, query, org, tag, 1, start+limit, sortExpr)
			if err != nil {
				return 0, nil, nil, err
			}
			total = int(resp.Total)
			if start < len(resp.Results) {
				end := min(start+limit, len(resp.Results))
				items = resp.Results[start:end]
			}
		default:
			page := (start / limit) + 1
			offset := start % limit
			resp1, err := p.fetchDKAN2SearchPage(ctx, portal, query, org, tag, page, limit, sortExpr)
			if err != nil {
				return 0, nil, nil, err
			}
			resp2, err := p.fetchDKAN2SearchPage(ctx, portal, query, org, tag, page+1, limit, sortExpr)
			if err != nil {
				return 0, nil, nil, err
			}
			total = int(resp1.Total)
			combined := make([]dkan2Dataset, 0, len(resp1.Results)+len(resp2.Results))
			combined = append(combined, resp1.Results...)
			combined = append(combined, resp2.Results...)
			if offset < len(combined) {
				end := min(offset+limit, len(combined))
				items = combined[offset:end]
			}
		}
	}

	pkgs := make([]ckanPackage, 0, len(items))
	summaries := make([]DatasetSummary, 0, len(items))
	for _, ds := range items {
		pkg := dkan2ToPackage(ds)
		pkgs = append(pkgs, pkg)
		summaries = append(summaries, p.summarizePackage(portal, pkg))
	}
	var facets *SearchFacets
	if params.FacetLimit > 0 {
		facets = computePackageFacets(pkgs, params.FacetLimit)
	}
	return total, summaries, facets, nil
}

func dkan2ToPackage(ds dkan2Dataset) ckanPackage {
	pkg := ckanPackage{
		ID:               ds.Identifier,
		Name:             ds.Identifier,
		Title:            ds.Title,
		Notes:            ds.Description,
		LicenseTitle:     ds.License,
		MetadataCreated:  ds.Issued,
		MetadataModified: ds.Modified,
	}
	if ds.Publisher != nil && strings.TrimSpace(ds.Publisher.Name) != "" {
		pkg.Organization = &ckanOrganization{
			Name:  ds.Publisher.Name,
			Title: ds.Publisher.Name,
		}
	}
	if len(ds.Keyword) > 0 {
		pkg.Tags = make([]ckanTag, 0, len(ds.Keyword))
		for _, kw := range ds.Keyword {
			s := strings.TrimSpace(string(kw))
			if s != "" {
				pkg.Tags = append(pkg.Tags, ckanTag{Name: s, DisplayName: s})
			}
		}
	}
	if len(ds.Distribution) > 0 {
		pkg.Resources = make([]ckanResource, 0, len(ds.Distribution))
		for _, dist := range ds.Distribution {
			pkg.Resources = append(pkg.Resources, ckanResource{
				ID:               dist.Identifier,
				Name:             firstNonEmpty(dist.Title, dist.Format, dist.MediaType, dist.Identifier),
				Format:           firstNonEmpty(dist.Format, dist.MediaType),
				Description:      dist.Description,
				URL:              firstNonEmpty(dist.DownloadURL, dist.AccessURL),
				MetadataModified: ds.Modified,
			})
		}
	}
	return pkg
}

func (p *DataMXProvider) fetchDKAN2Dataset(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
	endpoint := portal.BaseURL + "/api/1/metastore/schemas/dataset/items/" + url.PathEscape(id) + "?show-reference-ids=true"
	var ds dkan2Dataset
	if _, err := p.httpClient.GetJSONConditional(ctx, endpoint, &ds, nil); err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return ckanPackage{}, true, nil
		}
		return ckanPackage{}, false, err
	}
	if strings.TrimSpace(ds.Identifier) == "" && strings.TrimSpace(ds.Title) == "" {
		return ckanPackage{}, true, nil
	}
	return dkan2ToPackage(ds), false, nil
}

func (p *DataMXProvider) fetchDKAN2Resource(ctx context.Context, portal CKANPortal, resID string) (ckanResource, bool, error) {
	endpoint := portal.BaseURL + "/api/1/metastore/schemas/distribution/items/" + url.PathEscape(resID)
	var dist dkan2Distribution
	if _, err := p.httpClient.GetJSONConditional(ctx, endpoint, &dist, nil); err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return ckanResource{}, true, nil
		}
		return ckanResource{}, false, err
	}
	id := firstNonEmpty(dist.Identifier, resID)
	if strings.TrimSpace(dist.Title) == "" && strings.TrimSpace(dist.DownloadURL) == "" && strings.TrimSpace(dist.AccessURL) == "" && strings.TrimSpace(dist.Identifier) == "" {
		return ckanResource{}, true, nil
	}
	return ckanResource{
		ID:          id,
		Name:        firstNonEmpty(dist.Title, dist.Format, dist.MediaType, id),
		Format:      firstNonEmpty(dist.Format, dist.MediaType),
		Description: dist.Description,
		URL:         firstNonEmpty(dist.DownloadURL, dist.AccessURL),
	}, false, nil
}

// --- DKAN 1 (Drupal 7) models & adapter methods ---

// dkan1PackageList handles both nested result: [[pkg, ...]] (Zapopan) and flat [pkg, ...].
type dkan1PackageList []ckanPackage

func (l *dkan1PackageList) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*l = nil
		return nil
	}
	var nested [][]ckanPackage
	if err := json.Unmarshal(trimmed, &nested); err == nil {
		var out []ckanPackage
		for _, batch := range nested {
			out = append(out, batch...)
		}
		*l = out
		return nil
	}
	var flat []ckanPackage
	if err := json.Unmarshal(trimmed, &flat); err != nil {
		return err
	}
	*l = flat
	return nil
}

// dkan1SinglePackage handles both 1-element array result: [pkg] and object result: pkg.
type dkan1SinglePackage struct {
	pkg   ckanPackage
	found bool
}

func (s *dkan1SinglePackage) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		s.found = false
		return nil
	}
	if trimmed[0] == '[' {
		var list []ckanPackage
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return err
		}
		if len(list) == 0 {
			s.found = false
			return nil
		}
		s.pkg = list[0]
		s.found = true
		return nil
	}
	var pkg ckanPackage
	if err := json.Unmarshal(trimmed, &pkg); err != nil {
		return err
	}
	s.pkg = pkg
	s.found = strings.TrimSpace(pkg.ID) != "" || strings.TrimSpace(pkg.Name) != "" || strings.TrimSpace(pkg.Title) != ""
	return nil
}

type dkan1DatastoreResponse struct {
	Success bool                `json:"success"`
	Error   any                 `json:"error"`
	Result  ckanDatastoreResult `json:"result"`
}

func (a *dkan1Adapter) Search(ctx context.Context, portal CKANPortal, params searchParams) (int, []DatasetSummary, *SearchFacets, error) {
	pkgs, err := a.loadPackages(ctx, portal)
	if err != nil {
		return 0, nil, nil, err
	}

	filtered := filterDKAN1Packages(pkgs, params.Query, params.Org, params.Tag, params.Format, params.ModifiedFrom, params.ModifiedTo)
	sortDKAN1Packages(filtered, params.SortExpr)

	var facets *SearchFacets
	if params.FacetLimit > 0 {
		facets = computePackageFacets(filtered, params.FacetLimit)
	}

	total := len(filtered)
	if params.Start >= total {
		return total, []DatasetSummary{}, facets, nil
	}
	end := min(params.Start+params.Limit, total)
	summaries := make([]DatasetSummary, 0, end-params.Start)
	for _, pkg := range filtered[params.Start:end] {
		summaries = append(summaries, a.p.summarizePackage(portal, pkg))
	}
	return total, summaries, facets, nil
}

func (a *dkan1Adapter) GetDataset(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
	return a.p.fetchDKAN1Dataset(ctx, portal, id)
}

func (a *dkan1Adapter) GetResource(ctx context.Context, portal CKANPortal, resID string) (ckanResource, bool, error) {
	return a.p.ckan.GetResource(ctx, portal, resID)
}

func (a *dkan1Adapter) QueryDatastore(ctx context.Context, portal CKANPortal, res ckanResource, q datastoreQuery) (datastorePage, bool, error) {
	params := url.Values{}
	params.Set("resource_id", res.ID)
	params.Set("limit", strconv.Itoa(q.Limit))
	params.Set("offset", strconv.Itoa(q.Offset))
	if q.Query != "" {
		params.Set("query", q.Query)
	}
	for k, v := range q.Filters {
		params.Set("filters["+k+"]", v)
	}
	if len(q.Fields) > 0 {
		params.Set("fields", strings.Join(q.Fields, ","))
	}
	if q.SortExpr != "" {
		params.Set("sort", q.SortExpr)
	}
	endpoint := portal.BaseURL + "/api/action/datastore/search.json?" + params.Encode()

	var resp dkan1DatastoreResponse
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success && resp.Error == nil }); err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && (httpErr.StatusCode == http.StatusNotFound || httpErr.StatusCode == http.StatusBadRequest) {
			return datastorePage{}, false, nil
		}
		if errors.Is(err, client.ErrInvalidJSON) {
			return datastorePage{}, false, nil
		}
		return datastorePage{}, true, err
	}
	if resp.Error != nil || !resp.Success {
		return datastorePage{}, false, nil
	}

	rawCols := make([]string, 0, len(resp.Result.Fields))
	for _, f := range resp.Result.Fields {
		if f.ID != "" {
			rawCols = append(rawCols, f.ID)
		}
	}
	if len(rawCols) == 0 && len(resp.Result.Records) > 0 {
		for k := range resp.Result.Records[0] {
			rawCols = append(rawCols, k)
		}
		slices.Sort(rawCols)
	}
	if len(q.Fields) > 0 && len(rawCols) > 0 {
		rawCols = filterRequestedColumns(rawCols, q.Fields)
	}

	return datastorePage{
		RawColumns: rawCols,
		Records:    resp.Result.Records,
		Total:      resp.Result.Total,
	}, true, nil
}

func (a *dkan1Adapter) ListOrganizations(ctx context.Context, portal CKANPortal) ([]OrganizationSummary, error) {
	pkgs, err := a.loadPackages(ctx, portal)
	if err != nil {
		return nil, err
	}
	byKey := make(map[string]*OrganizationSummary)
	order := make([]string, 0)
	for _, pkg := range pkgs {
		if pkg.Organization == nil {
			continue
		}
		slug := truncateText(cleanWhitespace(sanitizeUntrustedText(firstNonEmpty(pkg.Organization.Name, pkg.Organization.ID, pkg.Organization.Title), false)), maxFilterRunes)
		if slug == "" {
			continue
		}
		key := strings.ToLower(slug)
		if existing, ok := byKey[key]; ok {
			existing.NumConjuntos++
			continue
		}
		byKey[key] = &OrganizationSummary{
			Portal:       portal.ID,
			ID:           slug,
			Titulo:       truncateText(cleanWhitespace(sanitizeUntrustedText(firstNonEmpty(pkg.Organization.Title, slug), false)), maxTitleRunes),
			NumConjuntos: 1,
			Descripcion:  truncateText(cleanWhitespace(sanitizeUntrustedText(stripHTMLTags(pkg.Organization.Description), false)), maxSummaryRunes),
		}
		order = append(order, key)
	}
	out := make([]OrganizationSummary, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	return out, nil
}

func filterDKAN1Packages(pkgs []ckanPackage, query, org, tag, resFmt, modFrom, modTo string) []ckanPackage {
	rawTokens := strings.Fields(query)
	qTokens := make([]string, 0, len(rawTokens))
	for _, rawTok := range rawTokens {
		cleaned := strings.Trim(rawTok, `()*?"'`)
		if cleaned == "" {
			continue
		}
		if _, isOp := reservedSolrKeywords[strings.ToUpper(cleaned)]; isOp {
			continue
		}
		if folded := foldSearchText(cleaned); folded != "" {
			qTokens = append(qTokens, folded)
		}
	}
	orgNorm := foldSearchText(org)
	tagNorm := foldSearchText(tag)

	out := make([]ckanPackage, 0, len(pkgs))
	for _, pkg := range pkgs {
		if orgNorm != "" {
			var orgName, orgTitle string
			if pkg.Organization != nil {
				orgName = foldSearchText(pkg.Organization.Name)
				orgTitle = foldSearchText(pkg.Organization.Title)
			}
			if orgName != orgNorm && orgTitle != orgNorm {
				continue
			}
		}
		if tagNorm != "" {
			matchedTag := false
			for _, t := range pkg.Tags {
				if foldSearchText(t.Name) == tagNorm || foldSearchText(t.DisplayName) == tagNorm {
					matchedTag = true
					break
				}
			}
			if !matchedTag {
				continue
			}
		}
		if !matchesExtraPackageFilters(pkg, resFmt, modFrom, modTo) {
			continue
		}
		if len(qTokens) > 0 {
			haystack := buildDKAN1SearchHaystack(pkg)
			allMatch := true
			for _, tok := range qTokens {
				if !strings.Contains(haystack, tok) {
					allMatch = false
					break
				}
			}
			if !allMatch {
				continue
			}
		}
		out = append(out, pkg)
	}
	return out
}

func matchesExtraPackageFilters(pkg ckanPackage, resFmt, modFrom, modTo string) bool {
	if resFmt != "" {
		matchedFmt := false
		for _, r := range pkg.Resources {
			if normalizeResourceFormat(r.Format) == resFmt {
				matchedFmt = true
				break
			}
		}
		if !matchedFmt {
			return false
		}
	}
	if modFrom != "" || modTo != "" {
		mod := shortDate(firstNonEmpty(pkg.MetadataModified, pkg.MetadataCreated))
		if len(mod) != 10 {
			return false
		}
		if modFrom != "" && mod < modFrom {
			return false
		}
		if modTo != "" && mod > modTo {
			return false
		}
	}
	return true
}

func computePackageFacets(pkgs []ckanPackage, limit int) *SearchFacets {
	if len(pkgs) == 0 || limit <= 0 {
		return nil
	}
	type counter struct {
		id    string
		label string
		total int
	}
	orgMap := make(map[string]*counter)
	fmtMap := make(map[string]*counter)
	tagMap := make(map[string]*counter)

	for _, pkg := range pkgs {
		if pkg.Organization != nil {
			slug := cleanWhitespace(sanitizeUntrustedText(firstNonEmpty(pkg.Organization.Name, pkg.Organization.Title), false))
			title := cleanWhitespace(sanitizeUntrustedText(firstNonEmpty(pkg.Organization.Title, slug), false))
			if slug != "" {
				k := strings.ToLower(slug)
				if c, ok := orgMap[k]; ok {
					c.total++
				} else {
					orgMap[k] = &counter{id: truncateText(slug, maxFilterRunes), label: truncateText(title, maxTitleRunes), total: 1}
				}
			}
		}
		for _, f := range extractUniqueFormats(pkg.Resources) {
			if c, ok := fmtMap[f]; ok {
				c.total++
			} else {
				fmtMap[f] = &counter{id: f, label: f, total: 1}
			}
		}
		for _, t := range extractTagNamesLimited(pkg.Tags, 0) {
			k := strings.ToLower(t)
			if c, ok := tagMap[k]; ok {
				c.total++
			} else {
				tagMap[k] = &counter{id: t, label: t, total: 1}
			}
		}
	}

	topN := func(m map[string]*counter) []FacetCount {
		if len(m) == 0 {
			return nil
		}
		list := make([]FacetCount, 0, len(m))
		for _, c := range m {
			list = append(list, FacetCount{ID: c.id, Nombre: c.label, Total: c.total})
		}
		slices.SortFunc(list, func(a, b FacetCount) int {
			if a.Total != b.Total {
				return b.Total - a.Total
			}
			return strings.Compare(a.ID, b.ID)
		})
		if len(list) > limit {
			list = list[:limit]
		}
		return list
	}

	sf := &SearchFacets{
		Organizaciones: topN(orgMap),
		Formatos:       topN(fmtMap),
		Etiquetas:      topN(tagMap),
	}
	if len(sf.Organizaciones) == 0 && len(sf.Formatos) == 0 && len(sf.Etiquetas) == 0 {
		return nil
	}
	return sf
}

func filterRequestedColumns(rawCols, requested []string) []string {
	byFold := make(map[string]string, len(rawCols))
	for _, c := range rawCols {
		byFold[foldSearchText(c)] = c
	}
	out := make([]string, 0, len(requested))
	seen := make(map[string]struct{}, len(requested))
	for _, req := range requested {
		match, ok := byFold[foldSearchText(req)]
		if !ok {
			continue
		}
		if _, dup := seen[match]; dup {
			continue
		}
		seen[match] = struct{}{}
		out = append(out, match)
	}
	return out
}

func buildDKAN1SearchHaystack(pkg ckanPackage) string {
	var b strings.Builder
	b.WriteString(pkg.Title)
	b.WriteByte(' ')
	b.WriteString(pkg.Name)
	b.WriteByte(' ')
	b.WriteString(stripHTMLTags(pkg.Notes))
	if pkg.Organization != nil {
		b.WriteByte(' ')
		b.WriteString(pkg.Organization.Title)
		b.WriteByte(' ')
		b.WriteString(pkg.Organization.Name)
	}
	for _, t := range pkg.Tags {
		b.WriteByte(' ')
		b.WriteString(t.DisplayName)
		b.WriteByte(' ')
		b.WriteString(t.Name)
	}
	for _, r := range pkg.Resources {
		b.WriteByte(' ')
		b.WriteString(r.Name)
		b.WriteByte(' ')
		b.WriteString(r.Format)
	}
	return foldSearchText(b.String())
}

func sortDKAN1Packages(pkgs []ckanPackage, sortExpr string) {
	trimmed := strings.TrimSpace(sortExpr)
	if trimmed == "" || len(pkgs) < 2 {
		return
	}
	clauses := strings.Split(trimmed, ",")
	type sortClause struct {
		field string
		desc  bool
	}
	parsed := make([]sortClause, 0, len(clauses))
	for _, c := range clauses {
		toks := strings.Fields(strings.TrimSpace(c))
		if len(toks) == 0 {
			continue
		}
		desc := true
		if len(toks) >= 2 && strings.EqualFold(toks[1], "asc") {
			desc = false
		}
		parsed = append(parsed, sortClause{field: strings.ToLower(toks[0]), desc: desc})
	}
	if len(parsed) == 0 {
		return
	}
	slices.SortStableFunc(pkgs, func(a, b ckanPackage) int {
		for _, cl := range parsed {
			var c int
			switch cl.field {
			case "metadata_modified":
				c = cmp.Compare(shortDate(a.MetadataModified), shortDate(b.MetadataModified))
			case "metadata_created":
				c = cmp.Compare(shortDate(a.MetadataCreated), shortDate(b.MetadataCreated))
			case "name":
				c = cmp.Compare(foldSearchText(a.Name), foldSearchText(b.Name))
			case "title":
				c = cmp.Compare(foldSearchText(firstNonEmpty(a.Title, a.Name)), foldSearchText(firstNonEmpty(b.Title, b.Name)))
			default:
				continue
			}
			if c != 0 {
				if cl.desc {
					return -c
				}
				return c
			}
		}
		return 0
	})
}

func foldSearchText(s string) string {
	lower := strings.ToLower(strings.TrimSpace(s))
	if lower == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(lower))
	for _, r := range lower {
		switch r {
		case 'á', 'à', 'ä', 'â', 'ã':
			b.WriteByte('a')
		case 'é', 'è', 'ë', 'ê':
			b.WriteByte('e')
		case 'í', 'ì', 'ï', 'î':
			b.WriteByte('i')
		case 'ó', 'ò', 'ö', 'ô', 'õ':
			b.WriteByte('o')
		case 'ú', 'ù', 'ü', 'û':
			b.WriteByte('u')
		case 'ñ':
			b.WriteByte('n')
		default:
			if unicode.IsMark(r) {
				continue
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (p *DataMXProvider) fetchDKAN1Dataset(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
	params := url.Values{}
	params.Set("id", id)
	endpoint := portal.BaseURL + "/api/3/action/package_show?" + params.Encode()

	var resp ckanResponse[dkan1SinglePackage]
	if _, err := p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success }); err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return ckanPackage{}, true, nil
		}
		return ckanPackage{}, false, err
	}
	if !resp.Success {
		if isCKANNotFoundError(resp.Error) {
			return ckanPackage{}, true, nil
		}
		return ckanPackage{}, false, fmt.Errorf("dkan1 api error: %s", extractCKANError(resp.Error))
	}
	if !resp.Result.found {
		return ckanPackage{}, true, nil
	}
	return resp.Result.pkg, false, nil
}

// datasetErrorEndpoint returns a redacted upstream path label suitable for logs.
func datasetErrorEndpoint(portal CKANPortal) string {
	switch portal.platform() {
	case PlatformDKAN2:
		return portal.BaseURL + "/api/1/metastore/schemas/dataset/items"
	case PlatformGeoNode2:
		return portal.BaseURL + "/api/v2/datasets"
	case PlatformGeoNode1:
		return portal.BaseURL + "/api/layers"
	case PlatformArcGISHub:
		return portal.BaseURL + "/api/feed/dcat-us/1.1.json"
	case PlatformArcGISREST:
		return portal.BaseURL + defaultArcGISRESTHealthPath
	case PlatformOGCWFS:
		return portal.BaseURL + "/geoserver/ows"
	case PlatformTesseract:
		return portal.BaseURL + "/cubes"
	case PlatformPueblaSEI:
		return portal.BaseURL + "/api/v1/metadata"
	case PlatformPueblaSPED:
		return portal.BaseURL + "/api/v1/indicadores"
	default:
		return portal.BaseURL + "/api/3/action/package_show"
	}
}
