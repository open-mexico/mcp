package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/open-mexico/mcp-mexico/internal/client"
)

const (
	geonodeWFSMaxFeatures = "1000"
	geonodeOrgListLimit   = 100
)

var (
	geonodeNumericIDRx = regexp.MustCompile(`^[0-9]{1,20}$`)
	geonodeUUIDRx      = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// --- Shared GeoNode helpers ---

func parseGeoNodeResourceID(resID string) (datasetID, suffix string, ok bool) {
	idx := strings.LastIndexByte(resID, '-')
	if idx <= 0 || idx >= len(resID)-1 {
		return "", "", false
	}
	left := resID[:idx]
	right := strings.ToLower(resID[idx+1:])
	if !geonodeNumericIDRx.MatchString(left) {
		return "", "", false
	}
	switch right {
	case "csv", "geojson", "download", "wms", "wfs", "pdf", "html":
		return left, right, true
	default:
		return "", "", false
	}
}

func resolvePortalURL(baseURL, rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "//") {
		trimmed = strings.TrimRight(strings.TrimSpace(baseURL), "/") + trimmed
	}
	return sanitizeExternalURL(trimmed)
}

func buildGeoNodeWFSURL(baseURL, typeName, outputFormat string) string {
	return buildGeoNodeWFSURLWithOWS("", baseURL, typeName, outputFormat)
}

func stripOWSQuery(rawOWS string) string {
	safe := sanitizeExternalURL(rawOWS)
	if safe == "" {
		return ""
	}
	u, err := url.Parse(safe)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "?")
}

func buildGeoNodeWFSURLWithOWS(owsEndpoint, baseURL, typeName, outputFormat string) string {
	cleanedType := strings.TrimSpace(typeName)
	if cleanedType == "" {
		return ""
	}
	owsBase := stripOWSQuery(owsEndpoint)
	if owsBase == "" {
		cleanedBase := strings.TrimRight(strings.TrimSpace(baseURL), "/")
		if cleanedBase == "" {
			return ""
		}
		owsBase = cleanedBase + "/geoserver/ows"
	}
	params := url.Values{}
	params.Set("service", "WFS")
	params.Set("version", "1.0.0")
	params.Set("request", "GetFeature")
	params.Set("typeName", cleanedType)
	params.Set("outputFormat", outputFormat)
	params.Set("maxFeatures", geonodeWFSMaxFeatures)
	return sanitizeExternalURL(owsBase + "?" + params.Encode())
}

// --- GeoNode v2 (REST API v2, e.g. ide.sedatu.gob.mx) ---

type geonode2ListResponse struct {
	Total    flexInt           `json:"total"`
	Page     int               `json:"page"`
	PageSize int               `json:"page_size"`
	Datasets []geonode2Dataset `json:"datasets"`
}

type geonode2DetailResponse struct {
	Dataset *geonode2Dataset `json:"dataset"`
}

type geonode2Dataset struct {
	PK           flexSize          `json:"pk"`
	UUID         string            `json:"uuid"`
	Name         string            `json:"name"`
	Alternate    string            `json:"alternate"`
	Title        string            `json:"title"`
	RawAbstract  string            `json:"raw_abstract"`
	Abstract     string            `json:"abstract"`
	Date         string            `json:"date"`
	Created      string            `json:"created"`
	LastUpdated  string            `json:"last_updated"`
	Subtype      string            `json:"subtype"`
	ResourceType string            `json:"resource_type"`
	DetailURL    string            `json:"detail_url"`
	DownloadURL  string            `json:"download_url"`
	OWSURL       string            `json:"ows_url"`
	License      *geonode2License  `json:"license"`
	Category     *geonode2Category `json:"category"`
	Group        *geonode2GroupRef `json:"group"`
	Owner        *geonode2User     `json:"owner"`
	Keywords     []geonode2Keyword `json:"keywords"`
	Links        []geonode2Link    `json:"links"`
}

type geonode2License struct {
	Identifier string
	Name       string
}

func (l *geonode2License) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		l.Name = strings.TrimSpace(s)
		return nil
	}
	var obj struct {
		Identifier string `json:"identifier"`
		Name       string `json:"name"`
	}
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return err
	}
	l.Identifier = strings.TrimSpace(obj.Identifier)
	l.Name = strings.TrimSpace(obj.Name)
	return nil
}

type geonode2Category struct {
	Identifier    string `json:"identifier"`
	GNDescription string `json:"gn_description"`
}

type geonode2GroupRef struct {
	Name  string
	Title string
	Slug  string
}

func (g *geonode2GroupRef) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		g.Name = strings.TrimSpace(s)
		g.Title = g.Name
		return nil
	}
	var obj struct {
		Name  string `json:"name"`
		Title string `json:"title"`
		Slug  string `json:"slug"`
	}
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return err
	}
	g.Name = strings.TrimSpace(obj.Name)
	g.Title = strings.TrimSpace(obj.Title)
	g.Slug = strings.TrimSpace(obj.Slug)
	return nil
}

type geonode2User struct {
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type geonode2Keyword struct {
	Name string
	Slug string
}

func (k *geonode2Keyword) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		k.Name = strings.TrimSpace(s)
		return nil
	}
	var obj struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return err
	}
	k.Name = strings.TrimSpace(obj.Name)
	k.Slug = strings.TrimSpace(obj.Slug)
	return nil
}

type geonode2Link struct {
	Extension string `json:"extension"`
	LinkType  string `json:"link_type"`
	Name      string `json:"name"`
	Mime      string `json:"mime"`
	URL       string `json:"url"`
}

type geonode2GroupsResponse struct {
	Total         flexInt                `json:"total"`
	GroupProfiles []geonode2GroupProfile `json:"group_profiles"`
}

type geonode2GroupProfile struct {
	PK          flexSize `json:"pk"`
	Title       string   `json:"title"`
	Slug        string   `json:"slug"`
	Description string   `json:"description"`
	Group       *struct {
		Name string `json:"name"`
	} `json:"group"`
}

type geonode2Adapter struct {
	p *DataMXProvider
}

func (a *geonode2Adapter) Platform() string { return PlatformGeoNode2 }

func mapGeoNode2Ordering(sortExpr string) string {
	trimmed := strings.TrimSpace(sortExpr)
	if trimmed == "" {
		return ""
	}
	firstClause := strings.TrimSpace(strings.Split(trimmed, ",")[0])
	tokens := strings.Fields(firstClause)
	if len(tokens) == 0 {
		return ""
	}
	prefix := "-"
	if len(tokens) >= 2 && strings.EqualFold(tokens[1], "asc") {
		prefix = ""
	}
	switch strings.ToLower(tokens[0]) {
	case "metadata_modified":
		return prefix + "last_updated"
	case "metadata_created":
		return prefix + "created"
	case "title", "name":
		return prefix + "title"
	case "views_recent":
		return prefix + "popular_count"
	default:
		return ""
	}
}

func buildGeoNode2SearchURL(baseURL string, params searchParams, page, pageSize int) string {
	q := url.Values{}
	if params.Query != "" {
		q.Set("search", params.Query)
		q.Add("search_fields", "title")
		q.Add("search_fields", "abstract")
	}
	if params.Org != "" {
		q.Set("filter{group.name}", params.Org)
	}
	if params.Tag != "" {
		q.Set("filter{keywords.name.icontains}", params.Tag)
	}
	if params.ModifiedFrom != "" {
		q.Set("filter{last_updated.gte}", params.ModifiedFrom)
	}
	if params.ModifiedTo != "" {
		q.Set("filter{last_updated.lte}", params.ModifiedTo+"T23:59:59Z")
	}
	if ordering := mapGeoNode2Ordering(params.SortExpr); ordering != "" {
		q.Set("ordering", ordering)
	}
	q.Set("page", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(pageSize))
	return strings.TrimRight(baseURL, "/") + "/api/v2/datasets/?" + q.Encode()
}

func (a *geonode2Adapter) fetchSearchPage(ctx context.Context, portal CKANPortal, params searchParams, page, pageSize int) (geonode2ListResponse, error) {
	endpoint := buildGeoNode2SearchURL(portal.BaseURL, params, page, pageSize)
	var resp geonode2ListResponse
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &resp, nil); err != nil {
		return geonode2ListResponse{}, err
	}
	return resp, nil
}

func (a *geonode2Adapter) Search(ctx context.Context, portal CKANPortal, params searchParams) (int, []DatasetSummary, *SearchFacets, error) {
	limit, start := params.Limit, params.Start
	hasLocalFilter := params.Format != ""
	var (
		total int
		items []geonode2Dataset
	)

	if hasLocalFilter {
		resp, err := a.fetchSearchPage(ctx, portal, params, 1, maxSearchLimit)
		if err != nil {
			return 0, nil, nil, err
		}
		filtered := make([]geonode2Dataset, 0, len(resp.Datasets))
		for _, ds := range resp.Datasets {
			pkg := geonode2ToPackage(portal, ds)
			if !matchesExtraPackageFilters(pkg, params.Format, "", "") {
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
			resp, err := a.fetchSearchPage(ctx, portal, params, page, limit)
			if err != nil {
				return 0, nil, nil, err
			}
			total = int(resp.Total)
			items = resp.Datasets
		case start+limit <= maxSearchLimit:
			resp, err := a.fetchSearchPage(ctx, portal, params, 1, start+limit)
			if err != nil {
				return 0, nil, nil, err
			}
			total = int(resp.Total)
			if start < len(resp.Datasets) {
				end := min(start+limit, len(resp.Datasets))
				items = resp.Datasets[start:end]
			}
		default:
			page := (start / limit) + 1
			offset := start % limit
			resp1, err := a.fetchSearchPage(ctx, portal, params, page, limit)
			if err != nil {
				return 0, nil, nil, err
			}
			resp2, err := a.fetchSearchPage(ctx, portal, params, page+1, limit)
			if err != nil {
				return 0, nil, nil, err
			}
			total = int(resp1.Total)
			combined := make([]geonode2Dataset, 0, len(resp1.Datasets)+len(resp2.Datasets))
			combined = append(combined, resp1.Datasets...)
			combined = append(combined, resp2.Datasets...)
			if offset < len(combined) {
				end := min(offset+limit, len(combined))
				items = combined[offset:end]
			}
		}
	}

	pkgs := make([]ckanPackage, 0, len(items))
	summaries := make([]DatasetSummary, 0, len(items))
	for _, ds := range items {
		pkg := geonode2ToPackage(portal, ds)
		pkgs = append(pkgs, pkg)
		summaries = append(summaries, a.p.summarizePackage(portal, pkg))
	}
	var facets *SearchFacets
	if params.FacetLimit > 0 {
		facets = computePackageFacets(pkgs, params.FacetLimit)
	}
	return total, summaries, facets, nil
}

func (a *geonode2Adapter) GetDataset(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
	cleaned := strings.TrimSpace(id)
	if cleaned == "" {
		return ckanPackage{}, true, nil
	}
	base := strings.TrimRight(portal.BaseURL, "/")
	if geonodeNumericIDRx.MatchString(cleaned) {
		endpoint := base + "/api/v2/datasets/" + url.PathEscape(cleaned)
		var resp geonode2DetailResponse
		if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &resp, nil); err != nil {
			var httpErr *client.HTTPError
			if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
				return ckanPackage{}, true, nil
			}
			return ckanPackage{}, false, err
		}
		if resp.Dataset == nil {
			return ckanPackage{}, true, nil
		}
		return geonode2ToPackage(portal, *resp.Dataset), false, nil
	}

	q := url.Values{}
	if geonodeUUIDRx.MatchString(cleaned) {
		q.Set("filter{uuid}", cleaned)
	} else {
		q.Set("filter{name}", cleaned)
	}
	q.Set("page", "1")
	q.Set("page_size", "1")
	endpoint := base + "/api/v2/datasets/?" + q.Encode()

	var listResp geonode2ListResponse
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &listResp, nil); err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return ckanPackage{}, true, nil
		}
		return ckanPackage{}, false, err
	}
	if len(listResp.Datasets) == 0 {
		return ckanPackage{}, true, nil
	}
	return geonode2ToPackage(portal, listResp.Datasets[0]), false, nil
}

func (a *geonode2Adapter) GetResource(ctx context.Context, portal CKANPortal, resID string) (ckanResource, bool, error) {
	dsID, _, ok := parseGeoNodeResourceID(strings.TrimSpace(resID))
	if !ok {
		return ckanResource{}, true, nil
	}
	pkg, notFound, err := a.GetDataset(ctx, portal, dsID)
	if err != nil || notFound {
		return ckanResource{}, notFound, err
	}
	target := strings.ToLower(strings.TrimSpace(resID))
	for _, r := range pkg.Resources {
		if strings.ToLower(r.ID) == target {
			return r, false, nil
		}
	}
	return ckanResource{}, true, nil
}

func (a *geonode2Adapter) QueryDatastore(_ context.Context, _ CKANPortal, _ ckanResource, _ datastoreQuery) (datastorePage, bool, error) {
	// GeoNode portals expose tabular data via WFS CSV/GeoJSON downloads rather than CKAN/DKAN DataStore APIs.
	return datastorePage{}, false, nil
}

func (a *geonode2Adapter) ListOrganizations(ctx context.Context, portal CKANPortal) ([]OrganizationSummary, error) {
	endpoint := strings.TrimRight(portal.BaseURL, "/") + "/api/v2/groups/?page=1&page_size=" + strconv.Itoa(geonodeOrgListLimit)
	var resp geonode2GroupsResponse
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &resp, nil); err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return []OrganizationSummary{}, nil
		}
		return nil, err
	}

	out := make([]OrganizationSummary, 0, len(resp.GroupProfiles))
	seen := make(map[string]struct{}, len(resp.GroupProfiles))
	for _, gp := range resp.GroupProfiles {
		groupName := ""
		if gp.Group != nil {
			groupName = gp.Group.Name
		}
		rawID := firstNonEmpty(groupName, gp.Slug, string(gp.PK))
		slug := truncateText(cleanWhitespace(sanitizeUntrustedText(rawID, false)), maxFilterRunes)
		if slug == "" {
			continue
		}
		key := strings.ToLower(slug)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		title := truncateText(cleanWhitespace(sanitizeUntrustedText(firstNonEmpty(gp.Title, slug), false)), maxTitleRunes)
		desc := truncateText(cleanWhitespace(sanitizeUntrustedText(stripHTMLTags(gp.Description), false)), maxSummaryRunes)
		out = append(out, OrganizationSummary{
			Portal:      portal.ID,
			ID:          slug,
			Titulo:      title,
			Descripcion: desc,
		})
	}
	return out, nil
}

func geonode2ToPackage(portal CKANPortal, ds geonode2Dataset) ckanPackage {
	id := firstNonEmpty(strings.TrimSpace(string(ds.PK)), ds.UUID, ds.Name)
	title := firstNonEmpty(ds.Title, ds.Name, id)
	modified := firstNonEmpty(ds.LastUpdated, ds.Date, ds.Created)
	created := firstNonEmpty(ds.Created, ds.Date)

	pkg := ckanPackage{
		ID:               id,
		Name:             firstNonEmpty(ds.Name, id),
		Title:            title,
		Notes:            firstNonEmpty(ds.RawAbstract, ds.Abstract),
		MetadataCreated:  created,
		MetadataModified: modified,
	}
	if ds.License != nil {
		pkg.LicenseID = ds.License.Identifier
		pkg.LicenseTitle = firstNonEmpty(ds.License.Name, ds.License.Identifier)
	}

	switch {
	case ds.Group != nil && firstNonEmpty(ds.Group.Name, ds.Group.Slug, ds.Group.Title) != "":
		slug := firstNonEmpty(ds.Group.Name, ds.Group.Slug, ds.Group.Title)
		pkg.Organization = &ckanOrganization{
			Name:  slug,
			Title: firstNonEmpty(ds.Group.Title, slug),
		}
	case ds.Category != nil && firstNonEmpty(ds.Category.Identifier, ds.Category.GNDescription) != "":
		slug := firstNonEmpty(ds.Category.Identifier, ds.Category.GNDescription)
		pkg.Organization = &ckanOrganization{
			Name:  slug,
			Title: firstNonEmpty(ds.Category.GNDescription, slug),
		}
	case ds.Owner != nil && strings.TrimSpace(ds.Owner.Username) != "":
		fullName := strings.TrimSpace(ds.Owner.FirstName + " " + ds.Owner.LastName)
		pkg.Organization = &ckanOrganization{
			Name:  ds.Owner.Username,
			Title: firstNonEmpty(fullName, ds.Owner.Username),
		}
	}

	seenTags := make(map[string]struct{}, len(ds.Keywords)+1)
	for _, kw := range ds.Keywords {
		label := firstNonEmpty(kw.Name, kw.Slug)
		if label == "" {
			continue
		}
		k := strings.ToLower(label)
		if _, dup := seenTags[k]; dup {
			continue
		}
		seenTags[k] = struct{}{}
		pkg.Tags = append(pkg.Tags, ckanTag{Name: firstNonEmpty(kw.Slug, label), DisplayName: label})
	}
	if ds.Category != nil && strings.TrimSpace(ds.Category.GNDescription) != "" {
		cat := strings.TrimSpace(ds.Category.GNDescription)
		if _, dup := seenTags[strings.ToLower(cat)]; !dup {
			pkg.Tags = append(pkg.Tags, ckanTag{Name: firstNonEmpty(ds.Category.Identifier, cat), DisplayName: cat})
		}
	}

	hasWFSLink := false
	var wfsURL, wmsURL, pdfURL string
	for _, l := range ds.Links {
		u := resolvePortalURL(portal.BaseURL, l.URL)
		if u == "" {
			continue
		}
		switch {
		case strings.EqualFold(l.LinkType, "OGC:WFS"):
			hasWFSLink = true
			if wfsURL == "" {
				wfsURL = u
			}
		case strings.EqualFold(l.LinkType, "OGC:WMS"):
			if wmsURL == "" {
				wmsURL = u
			}
		case strings.EqualFold(l.Extension, "pdf") && pdfURL == "":
			pdfURL = u
		}
	}

	owsEndpoint := firstNonEmpty(
		resolvePortalURL(portal.BaseURL, ds.OWSURL),
		wfsURL,
	)
	if owsEndpoint == "" && strings.Contains(strings.ToLower(wmsURL), "/geoserver/") {
		owsEndpoint = wmsURL
	}

	typeName := firstNonEmpty(ds.Alternate, ds.Name)
	isVector := strings.EqualFold(ds.Subtype, "vector") || hasWFSLink
	if isVector && typeName != "" && geonodeNumericIDRx.MatchString(id) {
		if csvURL := buildGeoNodeWFSURLWithOWS(owsEndpoint, portal.BaseURL, typeName, "csv"); csvURL != "" {
			pkg.Resources = append(pkg.Resources, ckanResource{
				ID:               id + "-csv",
				Name:             title + " (WFS CSV)",
				Format:           "CSV",
				Description:      "Tabla de atributos exportada desde GeoServer WFS en formato CSV (máx. 1000 registros).",
				URL:              csvURL,
				MetadataModified: modified,
			})
		}
		if geojsonURL := buildGeoNodeWFSURLWithOWS(owsEndpoint, portal.BaseURL, typeName, "application/json"); geojsonURL != "" {
			pkg.Resources = append(pkg.Resources, ckanResource{
				ID:               id + "-geojson",
				Name:             title + " (WFS GeoJSON)",
				Format:           "GEOJSON",
				Description:      "Capa geográfica exportada desde GeoServer WFS en formato GeoJSON (máx. 1000 registros).",
				URL:              geojsonURL,
				MetadataModified: modified,
			})
		}
	}

	if dlURL := resolvePortalURL(portal.BaseURL, ds.DownloadURL); dlURL != "" && id != "" {
		pkg.Resources = append(pkg.Resources, ckanResource{
			ID:               id + "-download",
			Name:             "Descarga directa del conjunto",
			Format:           "ZIP",
			URL:              dlURL,
			MetadataModified: modified,
		})
	}
	if wfsURL != "" && id != "" {
		pkg.Resources = append(pkg.Resources, ckanResource{
			ID:               id + "-wfs",
			Name:             "Servicio OGC WFS",
			Format:           "WFS",
			URL:              wfsURL,
			MetadataModified: modified,
		})
	}
	if wmsURL != "" && id != "" {
		pkg.Resources = append(pkg.Resources, ckanResource{
			ID:               id + "-wms",
			Name:             "Servicio OGC WMS",
			Format:           "WMS",
			URL:              wmsURL,
			MetadataModified: modified,
		})
	}
	if pdfURL != "" && id != "" {
		pkg.Resources = append(pkg.Resources, ckanResource{
			ID:               id + "-pdf",
			Name:             "Vista de mapa (PDF)",
			Format:           "PDF",
			URL:              pdfURL,
			MetadataModified: modified,
		})
	}
	if detailURL := resolvePortalURL(portal.BaseURL, ds.DetailURL); detailURL != "" && id != "" {
		pkg.Resources = append(pkg.Resources, ckanResource{
			ID:               id + "-html",
			Name:             "Ficha en portal GeoNode",
			Format:           "HTML",
			URL:              detailURL,
			MetadataModified: modified,
		})
	}

	return pkg
}

// --- GeoNode v1 (Tastypie API, e.g. sieg.cdmx.gob.mx) ---

type geonode1ListResponse[T any] struct {
	Meta struct {
		TotalCount flexInt `json:"total_count"`
		Limit      int     `json:"limit"`
		Offset     int     `json:"offset"`
	} `json:"meta"`
	Objects []T `json:"objects"`
}

type geonode1Layer struct {
	ID                    flexSize          `json:"id"`
	UUID                  string            `json:"uuid"`
	Name                  string            `json:"name"`
	Typename              string            `json:"typename"`
	Workspace             string            `json:"workspace"`
	Title                 string            `json:"title"`
	Abstract              string            `json:"abstract"`
	Date                  string            `json:"date"`
	DetailURL             string            `json:"detail_url"`
	DistributionURL       string            `json:"distribution_url"`
	StoreType             string            `json:"storeType"`
	SRID                  string            `json:"srid"`
	CategoryGNDescription string            `json:"category__gn_description"`
	OwnerUsername         string            `json:"owner__username"`
	Category              *geonode1Category `json:"category"`
	Owner                 *geonode1Owner    `json:"owner"`
}

type geonode1Category struct {
	Identifier    string  `json:"identifier"`
	GNDescription string  `json:"gn_description"`
	Description   string  `json:"description"`
	Count         flexInt `json:"count"`
}

type geonode1Owner struct {
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type geonode1Group struct {
	ID          flexSize `json:"id"`
	Slug        string   `json:"slug"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
}

type geonode1Adapter struct {
	p *DataMXProvider
}

func (a *geonode1Adapter) Platform() string { return PlatformGeoNode1 }

func mapGeoNode1OrderBy(sortExpr string) string {
	trimmed := strings.TrimSpace(sortExpr)
	if trimmed == "" {
		return ""
	}
	firstClause := strings.TrimSpace(strings.Split(trimmed, ",")[0])
	tokens := strings.Fields(firstClause)
	if len(tokens) == 0 {
		return ""
	}
	prefix := "-"
	if len(tokens) >= 2 && strings.EqualFold(tokens[1], "asc") {
		prefix = ""
	}
	switch strings.ToLower(tokens[0]) {
	case "metadata_modified", "metadata_created":
		return prefix + "date"
	case "title", "name":
		return prefix + "title"
	case "views_recent":
		return prefix + "popular_count"
	default:
		return ""
	}
}

func buildGeoNode1SearchURL(baseURL string, params searchParams, limit, offset int) string {
	q := url.Values{}
	if params.Query != "" {
		q.Set("title__icontains", params.Query)
	}
	if params.ModifiedFrom != "" {
		q.Set("date__gte", params.ModifiedFrom)
	}
	if params.ModifiedTo != "" {
		q.Set("date__lte", params.ModifiedTo+"T23:59:59")
	}
	if orderBy := mapGeoNode1OrderBy(params.SortExpr); orderBy != "" {
		q.Set("order_by", orderBy)
	}
	q.Set("limit", strconv.Itoa(limit))
	q.Set("offset", strconv.Itoa(offset))
	return strings.TrimRight(baseURL, "/") + "/api/layers/?" + q.Encode()
}

func (a *geonode1Adapter) Search(ctx context.Context, portal CKANPortal, params searchParams) (int, []DatasetSummary, *SearchFacets, error) {
	hasLocalFilter := params.Org != "" || params.Tag != "" || params.Format != ""
	reqLimit := params.Limit
	reqOffset := params.Start
	if hasLocalFilter {
		reqLimit = maxSearchLimit
		reqOffset = 0
	}

	endpoint := buildGeoNode1SearchURL(portal.BaseURL, params, reqLimit, reqOffset)
	var resp geonode1ListResponse[geonode1Layer]
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &resp, nil); err != nil {
		return 0, nil, nil, err
	}

	if hasLocalFilter {
		orgFold := foldSearchText(params.Org)
		tagFold := foldSearchText(params.Tag)
		filteredPkgs := make([]ckanPackage, 0, len(resp.Objects))
		for _, layer := range resp.Objects {
			pkg := geonode1ToPackage(portal, layer)
			if !matchesExtraPackageFilters(pkg, params.Format, "", "") {
				continue
			}
			if orgFold != "" && !matchesPackageOrg(pkg, orgFold) {
				continue
			}
			if tagFold != "" && !matchesPackageTag(pkg, tagFold) {
				continue
			}
			filteredPkgs = append(filteredPkgs, pkg)
		}
		total := len(filteredPkgs)
		var facets *SearchFacets
		if params.FacetLimit > 0 {
			facets = computePackageFacets(filteredPkgs, params.FacetLimit)
		}
		if params.Start >= total {
			return total, []DatasetSummary{}, facets, nil
		}
		end := min(params.Start+params.Limit, total)
		summaries := make([]DatasetSummary, 0, end-params.Start)
		for _, pkg := range filteredPkgs[params.Start:end] {
			summaries = append(summaries, a.p.summarizePackage(portal, pkg))
		}
		return total, summaries, facets, nil
	}

	pkgs := make([]ckanPackage, 0, len(resp.Objects))
	summaries := make([]DatasetSummary, 0, len(resp.Objects))
	for _, layer := range resp.Objects {
		pkg := geonode1ToPackage(portal, layer)
		pkgs = append(pkgs, pkg)
		summaries = append(summaries, a.p.summarizePackage(portal, pkg))
	}
	var facets *SearchFacets
	if params.FacetLimit > 0 {
		facets = computePackageFacets(pkgs, params.FacetLimit)
	}
	return int(resp.Meta.TotalCount), summaries, facets, nil
}

func matchesPackageOrg(pkg ckanPackage, orgFold string) bool {
	if pkg.Organization == nil {
		return false
	}
	return strings.Contains(foldSearchText(pkg.Organization.Name), orgFold) ||
		strings.Contains(foldSearchText(pkg.Organization.Title), orgFold)
}

func matchesPackageTag(pkg ckanPackage, tagFold string) bool {
	for _, t := range pkg.Tags {
		if strings.Contains(foldSearchText(t.Name), tagFold) ||
			strings.Contains(foldSearchText(t.DisplayName), tagFold) {
			return true
		}
	}
	return false
}

func (a *geonode1Adapter) GetDataset(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
	cleaned := strings.TrimSpace(id)
	if !geonodeNumericIDRx.MatchString(cleaned) {
		return ckanPackage{}, true, nil
	}
	endpoint := strings.TrimRight(portal.BaseURL, "/") + "/api/layers/" + url.PathEscape(cleaned) + "/"
	var layer geonode1Layer
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &layer, nil); err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return ckanPackage{}, true, nil
		}
		return ckanPackage{}, false, err
	}
	if strings.TrimSpace(string(layer.ID)) == "" && strings.TrimSpace(layer.Title) == "" {
		return ckanPackage{}, true, nil
	}
	return geonode1ToPackage(portal, layer), false, nil
}

func (a *geonode1Adapter) GetResource(ctx context.Context, portal CKANPortal, resID string) (ckanResource, bool, error) {
	dsID, _, ok := parseGeoNodeResourceID(strings.TrimSpace(resID))
	if !ok {
		return ckanResource{}, true, nil
	}
	pkg, notFound, err := a.GetDataset(ctx, portal, dsID)
	if err != nil || notFound {
		return ckanResource{}, notFound, err
	}
	target := strings.ToLower(strings.TrimSpace(resID))
	for _, r := range pkg.Resources {
		if strings.ToLower(r.ID) == target {
			return r, false, nil
		}
	}
	return ckanResource{}, true, nil
}

func (a *geonode1Adapter) QueryDatastore(_ context.Context, _ CKANPortal, _ ckanResource, _ datastoreQuery) (datastorePage, bool, error) {
	return datastorePage{}, false, nil
}

func (a *geonode1Adapter) ListOrganizations(ctx context.Context, portal CKANPortal) ([]OrganizationSummary, error) {
	base := strings.TrimRight(portal.BaseURL, "/")
	groupsEndpoint := base + "/api/groups/?limit=" + strconv.Itoa(geonodeOrgListLimit)
	var groupsResp geonode1ListResponse[geonode1Group]
	if _, err := a.p.httpClient.GetJSONConditional(ctx, groupsEndpoint, &groupsResp, nil); err == nil && len(groupsResp.Objects) > 0 {
		out := make([]OrganizationSummary, 0, len(groupsResp.Objects))
		seen := make(map[string]struct{}, len(groupsResp.Objects))
		for _, g := range groupsResp.Objects {
			slug := truncateText(cleanWhitespace(sanitizeUntrustedText(firstNonEmpty(g.Slug, g.Title, string(g.ID)), false)), maxFilterRunes)
			if slug == "" {
				continue
			}
			key := strings.ToLower(slug)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, OrganizationSummary{
				Portal:      portal.ID,
				ID:          slug,
				Titulo:      truncateText(cleanWhitespace(sanitizeUntrustedText(firstNonEmpty(g.Title, slug), false)), maxTitleRunes),
				Descripcion: truncateText(cleanWhitespace(sanitizeUntrustedText(stripHTMLTags(g.Description), false)), maxSummaryRunes),
			})
		}
		return out, nil
	}

	catsEndpoint := base + "/api/categories/?limit=" + strconv.Itoa(geonodeOrgListLimit)
	var catsResp geonode1ListResponse[geonode1Category]
	if _, err := a.p.httpClient.GetJSONConditional(ctx, catsEndpoint, &catsResp, nil); err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return []OrganizationSummary{}, nil
		}
		return nil, err
	}
	out := make([]OrganizationSummary, 0, len(catsResp.Objects))
	for _, c := range catsResp.Objects {
		slug := truncateText(cleanWhitespace(sanitizeUntrustedText(firstNonEmpty(c.Identifier, c.GNDescription), false)), maxFilterRunes)
		if slug == "" {
			continue
		}
		out = append(out, OrganizationSummary{
			Portal:       portal.ID,
			ID:           slug,
			Titulo:       truncateText(cleanWhitespace(sanitizeUntrustedText(firstNonEmpty(c.GNDescription, slug), false)), maxTitleRunes),
			NumConjuntos: int(c.Count),
			Descripcion:  truncateText(cleanWhitespace(sanitizeUntrustedText(stripHTMLTags(c.Description), false)), maxSummaryRunes),
		})
	}
	return out, nil
}

func extractGeoNode1TypeName(layer geonode1Layer) string {
	if t := strings.TrimSpace(layer.Typename); t != "" {
		return t
	}
	if ws := strings.TrimSpace(layer.Workspace); ws != "" && strings.TrimSpace(layer.Name) != "" {
		return ws + ":" + strings.TrimSpace(layer.Name)
	}
	if detail := strings.TrimSpace(layer.DetailURL); detail != "" {
		if idx := strings.Index(detail, "/layers/"); idx >= 0 {
			rest := strings.Trim(detail[idx+len("/layers/"):], "/")
			if slash := strings.IndexByte(rest, '/'); slash > 0 {
				rest = rest[:slash]
			}
			if decoded, err := url.PathUnescape(rest); err == nil && strings.TrimSpace(decoded) != "" {
				return strings.TrimSpace(decoded)
			}
			if rest != "" {
				return rest
			}
		}
	}
	return strings.TrimSpace(layer.Name)
}

func geonode1ToPackage(portal CKANPortal, layer geonode1Layer) ckanPackage {
	id := firstNonEmpty(strings.TrimSpace(string(layer.ID)), layer.UUID, layer.Name)
	typeName := extractGeoNode1TypeName(layer)
	title := firstNonEmpty(layer.Title, layer.Name, typeName, id)

	pkg := ckanPackage{
		ID:               id,
		Name:             firstNonEmpty(layer.Name, typeName, id),
		Title:            title,
		Notes:            layer.Abstract,
		MetadataCreated:  layer.Date,
		MetadataModified: layer.Date,
	}

	switch {
	case layer.Category != nil && firstNonEmpty(layer.Category.Identifier, layer.Category.GNDescription) != "":
		slug := firstNonEmpty(layer.Category.Identifier, layer.Category.GNDescription)
		pkg.Organization = &ckanOrganization{
			Name:  slug,
			Title: firstNonEmpty(layer.Category.GNDescription, slug),
		}
	case strings.TrimSpace(layer.CategoryGNDescription) != "":
		cat := strings.TrimSpace(layer.CategoryGNDescription)
		pkg.Organization = &ckanOrganization{
			Name:  cat,
			Title: cat,
		}
	case layer.Owner != nil && strings.TrimSpace(layer.Owner.Username) != "":
		fullName := strings.TrimSpace(layer.Owner.FirstName + " " + layer.Owner.LastName)
		pkg.Organization = &ckanOrganization{
			Name:  layer.Owner.Username,
			Title: firstNonEmpty(fullName, layer.Owner.Username),
		}
	case strings.TrimSpace(layer.OwnerUsername) != "":
		pkg.Organization = &ckanOrganization{
			Name:  layer.OwnerUsername,
			Title: layer.OwnerUsername,
		}
	}

	if cat := firstNonEmpty(layer.CategoryGNDescription); cat != "" {
		pkg.Tags = append(pkg.Tags, ckanTag{Name: cat, DisplayName: cat})
	} else if layer.Category != nil && strings.TrimSpace(layer.Category.GNDescription) != "" {
		pkg.Tags = append(pkg.Tags, ckanTag{Name: firstNonEmpty(layer.Category.Identifier, layer.Category.GNDescription), DisplayName: layer.Category.GNDescription})
	}
	if srid := strings.TrimSpace(layer.SRID); srid != "" {
		pkg.Tags = append(pkg.Tags, ckanTag{Name: srid, DisplayName: srid})
	}

	isRaster := strings.EqualFold(layer.StoreType, "coverageStore")
	if !isRaster && typeName != "" && geonodeNumericIDRx.MatchString(id) {
		if csvURL := buildGeoNodeWFSURL(portal.BaseURL, typeName, "csv"); csvURL != "" {
			pkg.Resources = append(pkg.Resources, ckanResource{
				ID:               id + "-csv",
				Name:             title + " (WFS CSV)",
				Format:           "CSV",
				Description:      "Tabla de atributos exportada desde GeoServer WFS en formato CSV (máx. 1000 registros).",
				URL:              csvURL,
				MetadataModified: layer.Date,
			})
		}
		if geojsonURL := buildGeoNodeWFSURL(portal.BaseURL, typeName, "application/json"); geojsonURL != "" {
			pkg.Resources = append(pkg.Resources, ckanResource{
				ID:               id + "-geojson",
				Name:             title + " (WFS GeoJSON)",
				Format:           "GEOJSON",
				Description:      "Capa geográfica exportada desde GeoServer WFS en formato GeoJSON (máx. 1000 registros).",
				URL:              geojsonURL,
				MetadataModified: layer.Date,
			})
		}
	}

	if pageURL := resolvePortalURL(portal.BaseURL, firstNonEmpty(layer.DistributionURL, layer.DetailURL)); pageURL != "" && id != "" {
		pkg.Resources = append(pkg.Resources, ckanResource{
			ID:               id + "-html",
			Name:             "Ficha y descarga en portal GeoNode",
			Format:           "HTML",
			URL:              pageURL,
			MetadataModified: layer.Date,
		})
	}

	return pkg
}
