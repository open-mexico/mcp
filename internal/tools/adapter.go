package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/open-mexico/mcp-mexico/internal/client"
)

// searchParams captures normalized search filters across CKAN v3, DKAN 2, and DKAN 1 adapters.
type searchParams struct {
	Query        string
	Org          string
	Tag          string
	Format       string // normalized uppercase resource format (e.g. "CSV", "JSON", "XLSX")
	ModifiedFrom string // YYYY-MM-DD
	ModifiedTo   string // YYYY-MM-DD
	Limit        int
	Start        int
	SortExpr     string
	FacetLimit   int
}

// datastoreQuery captures normalized tabular row query parameters across portal DataStores.
type datastoreQuery struct {
	Filters  map[string]string
	Fields   []string
	Query    string
	SortExpr string
	Distinct bool
	Limit    int
	Offset   int
}

// datastorePage holds raw unmapped records and ordered columns returned by a portal DataStore.
type datastorePage struct {
	RawColumns []string
	Records    []map[string]any
	Total      int
	Notices    []string
}

// FacetCount summarizes one facet bucket (organization, format, or tag) in search results.
type FacetCount struct {
	ID     string `json:"id"`
	Nombre string `json:"nombre,omitempty"`
	Total  int    `json:"total"`
}

// SearchFacets holds aggregated counts returned when incluir_facetas is enabled.
type SearchFacets struct {
	Organizaciones []FacetCount `json:"organizaciones,omitempty"`
	Formatos       []FacetCount `json:"formatos,omitempty"`
	Etiquetas      []FacetCount `json:"etiquetas,omitempty"`
}

// OrganizationSummary describes a publishing institution inside an open-data portal.
type OrganizationSummary struct {
	Portal       string `json:"portal"`
	ID           string `json:"id"`
	Titulo       string `json:"titulo"`
	NumConjuntos int    `json:"num_conjuntos"`
	Descripcion  string `json:"descripcion,omitempty"`
}

// catalogAdapter abstracts platform-specific open-data portal APIs (CKAN v3, DKAN 2, DKAN 1,
// GeoNode v2, GeoNode v1, and future platforms such as Socrata or ArcGIS Hub) behind one uniform contract.
type catalogAdapter interface {
	Platform() string
	Search(ctx context.Context, portal CKANPortal, params searchParams) (int, []DatasetSummary, *SearchFacets, error)
	GetDataset(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error)
	GetResource(ctx context.Context, portal CKANPortal, resID string) (ckanResource, bool, error)
	QueryDatastore(ctx context.Context, portal CKANPortal, res ckanResource, q datastoreQuery) (datastorePage, bool, error)
	ListOrganizations(ctx context.Context, portal CKANPortal) ([]OrganizationSummary, error)
}

func (p *DataMXProvider) adapterFor(portal CKANPortal) catalogAdapter {
	switch portal.platform() {
	case PlatformDKAN2:
		return p.dkan2
	case PlatformDKAN1:
		return p.dkan1
	case PlatformGeoNode2:
		return p.geonode2
	case PlatformGeoNode1:
		return p.geonode1
	case PlatformArcGISHub:
		return p.arcgishub
	case PlatformArcGISREST:
		return p.arcgisREST
	case PlatformOGCWFS:
		return p.wfs
	case PlatformTesseract:
		return p.tesseract
	case PlatformPueblaSEI:
		return p.pueblaSEI
	case PlatformPueblaSPED:
		return p.pueblaSPED
	default:
		return p.ckan
	}
}

// --- CKAN v3 Adapter ---

type ckanAdapter struct {
	p *DataMXProvider
}

func (a *ckanAdapter) Platform() string { return PlatformCKAN }

func (a *ckanAdapter) Search(ctx context.Context, portal CKANPortal, params searchParams) (int, []DatasetSummary, *SearchFacets, error) {
	endpoint := buildCKANSearchURL(portal.BaseURL, params)

	var resp ckanResponse[ckanSearchResult]
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success }); err != nil {
		if msg, _, isAPI := extractCKANHTTPError(err); isAPI && msg != "" {
			return 0, nil, nil, &portalAPIError{portal: portal.ID, message: msg}
		}
		return 0, nil, nil, err
	}
	if !resp.Success {
		return 0, nil, nil, &portalAPIError{portal: portal.ID, message: extractCKANError(resp.Error)}
	}
	summaries := make([]DatasetSummary, 0, len(resp.Result.Results))
	for _, pkg := range resp.Result.Results {
		summaries = append(summaries, a.p.summarizePackage(portal, pkg))
	}
	var facets *SearchFacets
	if params.FacetLimit > 0 {
		if len(resp.Result.SearchFacets) > 0 {
			facets = parseCKANSearchFacets(resp.Result.SearchFacets, params.FacetLimit)
		}
		if facets == nil && len(summaries) > 0 {
			facets = summarizeFacetsFromDatasets(summaries, params.FacetLimit)
		}
	}
	return resp.Result.Count, summaries, facets, nil
}

func summarizeFacetsFromDatasets(summaries []DatasetSummary, limit int) *SearchFacets {
	if len(summaries) == 0 || limit <= 0 {
		return nil
	}
	type bucket struct {
		id    string
		label string
		total int
	}
	orgs := make(map[string]*bucket)
	fmts := make(map[string]*bucket)
	tags := make(map[string]*bucket)

	for _, ds := range summaries {
		orgID := firstNonEmpty(ds.OrganizacionID, ds.Organizacion)
		if orgID != "" {
			k := strings.ToLower(orgID)
			if b, ok := orgs[k]; ok {
				b.total++
			} else {
				orgs[k] = &bucket{id: orgID, label: firstNonEmpty(ds.Organizacion, orgID), total: 1}
			}
		}
		for _, f := range ds.FormatosRecursos {
			if f == "" {
				continue
			}
			if b, ok := fmts[f]; ok {
				b.total++
			} else {
				fmts[f] = &bucket{id: f, label: f, total: 1}
			}
		}
		for _, t := range ds.Etiquetas {
			if t == "" || strings.HasPrefix(t, "+") {
				continue
			}
			k := strings.ToLower(t)
			if b, ok := tags[k]; ok {
				b.total++
			} else {
				tags[k] = &bucket{id: t, label: t, total: 1}
			}
		}
	}

	toSorted := func(m map[string]*bucket) []FacetCount {
		if len(m) == 0 {
			return nil
		}
		out := make([]FacetCount, 0, len(m))
		for _, b := range m {
			out = append(out, FacetCount{ID: b.id, Nombre: b.label, Total: b.total})
		}
		sortFacetCounts(out)
		if len(out) > limit {
			out = out[:limit]
		}
		return out
	}

	sf := &SearchFacets{
		Organizaciones: toSorted(orgs),
		Formatos:       toSorted(fmts),
		Etiquetas:      toSorted(tags),
	}
	if len(sf.Organizaciones) == 0 && len(sf.Formatos) == 0 && len(sf.Etiquetas) == 0 {
		return nil
	}
	return sf
}

func parseCKANSearchFacets(raw map[string]ckanSearchFacet, limit int) *SearchFacets {
	convert := func(key string, normalizeFmt bool) []FacetCount {
		f, ok := raw[key]
		if !ok || len(f.Items) == 0 {
			return nil
		}
		items := slices.Clone(f.Items)
		slices.SortFunc(items, func(a, b ckanFacetItemJSON) int {
			if a.Count != b.Count {
				return b.Count - a.Count
			}
			return strings.Compare(a.Name, b.Name)
		})
		out := make([]FacetCount, 0, min(len(items), limit))
		seen := make(map[string]int)
		for _, it := range items {
			id := truncateText(cleanWhitespace(sanitizeUntrustedText(it.Name, false)), maxFilterRunes)
			label := truncateText(cleanWhitespace(sanitizeUntrustedText(firstNonEmpty(it.DisplayName, it.Name), false)), maxTitleRunes)
			if normalizeFmt {
				id = normalizeResourceFormat(it.Name)
				label = id
			}
			if id == "" || it.Count <= 0 {
				continue
			}
			if idx, exists := seen[id]; exists {
				out[idx].Total += it.Count
				continue
			}
			if len(out) >= limit {
				continue
			}
			seen[id] = len(out)
			out = append(out, FacetCount{ID: id, Nombre: label, Total: it.Count})
		}
		return out
	}

	sf := &SearchFacets{
		Organizaciones: convert("organization", false),
		Formatos:       convert("res_format", true),
		Etiquetas:      convert("tags", false),
	}
	if len(sf.Organizaciones) == 0 && len(sf.Formatos) == 0 && len(sf.Etiquetas) == 0 {
		return nil
	}
	return sf
}

func (a *ckanAdapter) GetDataset(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
	params := url.Values{}
	params.Set("id", id)
	endpoint := portal.BaseURL + "/api/3/action/package_show?" + params.Encode()

	var resp ckanResponse[ckanPackage]
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success }); err != nil {
		if msg, notFound, isAPI := extractCKANHTTPError(err); isAPI {
			if notFound {
				return ckanPackage{}, true, nil
			}
			if msg != "" {
				return ckanPackage{}, false, &portalAPIError{portal: portal.ID, message: msg}
			}
		}
		return ckanPackage{}, false, err
	}
	if !resp.Success {
		if isCKANNotFoundError(resp.Error) {
			return ckanPackage{}, true, nil
		}
		return ckanPackage{}, false, &portalAPIError{portal: portal.ID, message: extractCKANError(resp.Error)}
	}
	return resp.Result, false, nil
}

func (a *ckanAdapter) GetResource(ctx context.Context, portal CKANPortal, resID string) (ckanResource, bool, error) {
	params := url.Values{}
	params.Set("id", resID)
	showURL := portal.BaseURL + "/api/3/action/resource_show?" + params.Encode()

	var showResp ckanResponse[ckanResource]
	if _, err := a.p.httpClient.GetJSONConditional(ctx, showURL, &showResp, func() bool { return showResp.Success }); err != nil {
		if msg, notFound, isAPI := extractCKANHTTPError(err); isAPI {
			if notFound {
				return ckanResource{}, true, nil
			}
			if msg != "" {
				return ckanResource{}, false, &portalAPIError{portal: portal.ID, message: msg}
			}
		}
		return ckanResource{}, false, err
	}
	if !showResp.Success {
		if isCKANNotFoundError(showResp.Error) {
			return ckanResource{}, true, nil
		}
		return ckanResource{}, false, &portalAPIError{portal: portal.ID, message: extractCKANError(showResp.Error)}
	}
	return showResp.Result, false, nil
}

func (a *ckanAdapter) QueryDatastore(ctx context.Context, portal CKANPortal, res ckanResource, q datastoreQuery) (datastorePage, bool, error) {
	if !res.DatastoreActive {
		return datastorePage{}, false, nil
	}
	params := url.Values{}
	params.Set("resource_id", res.ID)
	params.Set("limit", strconv.Itoa(q.Limit))
	params.Set("offset", strconv.Itoa(q.Offset))
	if q.Query != "" {
		params.Set("q", q.Query)
	}
	if len(q.Filters) > 0 {
		rawFilters, err := json.Marshal(q.Filters)
		if err == nil {
			params.Set("filters", string(rawFilters))
		}
	}
	if len(q.Fields) > 0 {
		params.Set("fields", strings.Join(q.Fields, ","))
	}
	if q.SortExpr != "" {
		params.Set("sort", q.SortExpr)
	}
	if q.Distinct {
		params.Set("distinct", "true")
	}
	endpoint := portal.BaseURL + "/api/3/action/datastore_search?" + params.Encode()

	var resp ckanResponse[ckanDatastoreResult]
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success }); err != nil {
		if msg, notFound, isAPI := extractCKANHTTPError(err); isAPI {
			if notFound {
				return datastorePage{}, false, nil
			}
			if msg != "" {
				return datastorePage{}, true, &portalAPIError{portal: portal.ID, message: msg}
			}
		}
		return datastorePage{}, true, err
	}
	if !resp.Success {
		if isCKANNotFoundError(resp.Error) {
			return datastorePage{}, false, nil
		}
		return datastorePage{}, true, &portalAPIError{portal: portal.ID, message: extractCKANError(resp.Error)}
	}

	rawCols := make([]string, 0, len(resp.Result.Fields))
	for _, f := range resp.Result.Fields {
		if f.ID != "" && f.ID != "_id" {
			rawCols = append(rawCols, f.ID)
		}
	}
	if len(rawCols) == 0 && len(resp.Result.Fields) > 0 {
		for _, f := range resp.Result.Fields {
			if f.ID != "" {
				rawCols = append(rawCols, f.ID)
			}
		}
	}
	if len(rawCols) == 0 && len(resp.Result.Records) > 0 {
		for k := range resp.Result.Records[0] {
			if k != "_id" {
				rawCols = append(rawCols, k)
			}
		}
		slices.Sort(rawCols)
	}

	return datastorePage{
		RawColumns: rawCols,
		Records:    resp.Result.Records,
		Total:      resp.Result.Total,
	}, true, nil
}

func (a *ckanAdapter) ListOrganizations(ctx context.Context, portal CKANPortal) ([]OrganizationSummary, error) {
	endpoint := portal.BaseURL + "/api/3/action/organization_list?all_fields=true&include_dataset_count=true&limit=500"
	var resp ckanResponse[json.RawMessage]
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success }); err != nil {
		if msg, _, isAPI := extractCKANHTTPError(err); isAPI && msg != "" {
			return nil, &portalAPIError{portal: portal.ID, message: msg}
		}
		return nil, err
	}
	if !resp.Success {
		return nil, &portalAPIError{portal: portal.ID, message: extractCKANError(resp.Error)}
	}

	var rich []ckanOrganization
	if err := json.Unmarshal(resp.Result, &rich); err == nil {
		out := make([]OrganizationSummary, 0, len(rich))
		for _, org := range rich {
			slug := truncateText(cleanWhitespace(sanitizeUntrustedText(firstNonEmpty(org.Name, org.ID), false)), maxFilterRunes)
			if slug == "" {
				continue
			}
			out = append(out, OrganizationSummary{
				Portal:       portal.ID,
				ID:           slug,
				Titulo:       truncateText(cleanWhitespace(sanitizeUntrustedText(firstNonEmpty(org.Title, slug), false)), maxTitleRunes),
				NumConjuntos: org.PackageCount,
				Descripcion:  truncateText(cleanWhitespace(sanitizeUntrustedText(stripHTMLTags(org.Description), false)), maxSummaryRunes),
			})
		}
		return out, nil
	}

	var names []string
	if err := json.Unmarshal(resp.Result, &names); err != nil {
		return nil, client.ErrInvalidJSON
	}
	out := make([]OrganizationSummary, 0, len(names))
	for _, n := range names {
		slug := truncateText(cleanWhitespace(sanitizeUntrustedText(n, false)), maxFilterRunes)
		if slug == "" {
			continue
		}
		out = append(out, OrganizationSummary{
			Portal: portal.ID,
			ID:     slug,
			Titulo: slug,
		})
	}
	return out, nil
}

// --- DKAN 1 In-Memory Package Index Cache ---

type cachedDKAN1Catalog struct {
	pkgs      []ckanPackage
	expiresAt time.Time
}

type dkan1Adapter struct {
	p       *DataMXProvider
	mu      sync.RWMutex
	catalog map[string]cachedDKAN1Catalog
}

func newDKAN1Adapter(p *DataMXProvider) *dkan1Adapter {
	return &dkan1Adapter{
		p:       p,
		catalog: make(map[string]cachedDKAN1Catalog),
	}
}

func (a *dkan1Adapter) Platform() string { return PlatformDKAN1 }

func (a *dkan1Adapter) loadPackages(ctx context.Context, portal CKANPortal) ([]ckanPackage, error) {
	ttl := a.p.httpClient.CacheTTL()
	now := time.Now()
	if ttl > 0 {
		a.mu.RLock()
		if entry, ok := a.catalog[portal.BaseURL]; ok && now.Before(entry.expiresAt) {
			pkgs := entry.pkgs
			a.mu.RUnlock()
			client.RecordCacheStatus(ctx, true)
			return pkgs, nil
		}
		a.mu.RUnlock()
	}

	endpoint := fmt.Sprintf("%s/api/3/action/current_package_list_with_resources?limit=%d", portal.BaseURL, dkan1PackageListLimit)
	var resp ckanResponse[dkan1PackageList]
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success }); err != nil {
		return nil, err
	}
	if !resp.Success {
		return nil, &portalAPIError{portal: portal.ID, message: extractCKANError(resp.Error)}
	}
	pkgs := []ckanPackage(resp.Result)
	if ttl > 0 {
		a.mu.Lock()
		if len(a.catalog) >= 16 {
			clear(a.catalog)
		}
		a.catalog[portal.BaseURL] = cachedDKAN1Catalog{
			pkgs:      pkgs,
			expiresAt: now.Add(ttl),
		}
		a.mu.Unlock()
	}
	return pkgs, nil
}

// --- DKAN 2 Adapter ---

type dkan2Adapter struct {
	p *DataMXProvider
}

func (a *dkan2Adapter) Platform() string { return PlatformDKAN2 }

func (a *dkan2Adapter) ListOrganizations(ctx context.Context, portal CKANPortal) ([]OrganizationSummary, error) {
	// Aggregate publisher names and dataset counts from search results (works reliably across all DKAN 2 configurations).
	resp, err := a.p.fetchDKAN2SearchPage(ctx, portal, "", "", "", 1, maxSearchLimit, "")
	if err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return []OrganizationSummary{}, nil
		}
		return nil, err
	}
	byName := make(map[string]*OrganizationSummary)
	order := make([]string, 0)
	for _, ds := range resp.Results {
		if ds.Publisher == nil {
			continue
		}
		name := truncateText(cleanWhitespace(sanitizeUntrustedText(ds.Publisher.Name, false)), maxFilterRunes)
		if name == "" {
			continue
		}
		key := foldSearchText(name)
		if existing, ok := byName[key]; ok {
			existing.NumConjuntos++
			continue
		}
		byName[key] = &OrganizationSummary{
			Portal:       portal.ID,
			ID:           name,
			Titulo:       name,
			NumConjuntos: 1,
		}
		order = append(order, key)
	}
	out := make([]OrganizationSummary, 0, len(order))
	for _, k := range order {
		out = append(out, *byName[k])
	}
	return out, nil
}
