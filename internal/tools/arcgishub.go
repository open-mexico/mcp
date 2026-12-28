package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/open-mexico/mcp-mexico/internal/client"
)

const (
	maxIndexedPortalCaches = 24
	maxSafeResourceBaseLen = 112 // leaves room for "-geojson" within 128-rune resourceIDRx
)

var arcgisHexItemIDRx = regexp.MustCompile(`(?i)^[0-9a-f]{32}(_[0-9]{1,4})?$`)

// indexedPortalCatalog stores an in-memory normalized package/resource index for portals
// whose catalog endpoint returns a full collection (DCAT-US, OGC WFS, Tesseract, OpenAPI).
type indexedPortalCatalog struct {
	pkgs      []ckanPackage
	byID      map[string]ckanPackage
	resByID   map[string]ckanResource
	expiresAt time.Time
}

type indexedCatalogStore struct {
	mu      sync.RWMutex
	entries map[string]indexedPortalCatalog
}

func newIndexedCatalogStore() indexedCatalogStore {
	return indexedCatalogStore{
		entries: make(map[string]indexedPortalCatalog),
	}
}

func (s *indexedCatalogStore) get(ctx context.Context, key string, ttl time.Duration) (indexedPortalCatalog, bool) {
	if ttl <= 0 {
		return indexedPortalCatalog{}, false
	}
	now := time.Now()
	s.mu.RLock()
	entry, ok := s.entries[key]
	s.mu.RUnlock()
	if !ok || !now.Before(entry.expiresAt) {
		return indexedPortalCatalog{}, false
	}
	client.RecordCacheStatus(ctx, true)
	return entry, true
}

func (s *indexedCatalogStore) put(key string, ttl time.Duration, pkgs []ckanPackage, aliases map[string]string) indexedPortalCatalog {
	byID := make(map[string]ckanPackage, len(pkgs)*2)
	resByID := make(map[string]ckanResource, len(pkgs)*2)
	for _, pkg := range pkgs {
		if k := strings.ToLower(strings.TrimSpace(pkg.ID)); k != "" {
			byID[k] = pkg
		}
		if k := strings.ToLower(strings.TrimSpace(pkg.Name)); k != "" {
			if _, exists := byID[k]; !exists {
				byID[k] = pkg
			}
		}
		for _, r := range pkg.Resources {
			if rk := strings.ToLower(strings.TrimSpace(r.ID)); rk != "" {
				resByID[rk] = r
			}
		}
	}
	for alias, targetID := range aliases {
		ak := strings.ToLower(strings.TrimSpace(alias))
		tk := strings.ToLower(strings.TrimSpace(targetID))
		if ak == "" || tk == "" {
			continue
		}
		if pkg, ok := byID[tk]; ok {
			if _, exists := byID[ak]; !exists {
				byID[ak] = pkg
			}
		}
	}
	cat := indexedPortalCatalog{
		pkgs:      pkgs,
		byID:      byID,
		resByID:   resByID,
		expiresAt: time.Now().Add(ttl),
	}
	if ttl > 0 {
		s.mu.Lock()
		if len(s.entries) >= maxIndexedPortalCaches {
			clear(s.entries)
		}
		s.entries[key] = cat
		s.mu.Unlock()
	}
	return cat
}

func searchIndexedPackages(p *DataMXProvider, portal CKANPortal, pkgs []ckanPackage, params searchParams) (int, []DatasetSummary, *SearchFacets) {
	filtered := filterDKAN1Packages(pkgs, params.Query, params.Org, params.Tag, params.Format, params.ModifiedFrom, params.ModifiedTo)
	sortDKAN1Packages(filtered, params.SortExpr)

	var facets *SearchFacets
	if params.FacetLimit > 0 {
		facets = computePackageFacets(filtered, params.FacetLimit)
	}

	total := len(filtered)
	if params.Start >= total {
		return total, []DatasetSummary{}, facets
	}
	end := min(params.Start+params.Limit, total)
	summaries := make([]DatasetSummary, 0, end-params.Start)
	for _, pkg := range filtered[params.Start:end] {
		summaries = append(summaries, p.summarizePackage(portal, pkg))
	}
	return total, summaries, facets
}

func aggregatePackageOrganizations(portal CKANPortal, pkgs []ckanPackage) []OrganizationSummary {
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
	return out
}

// makeSafeIdentifier normalizes an arbitrary external identifier into a strict datasetIDRx/resourceIDRx token.
func makeSafeIdentifier(raw string, maxLen int) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || maxLen <= 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(trimmed), maxLen))
	for _, r := range trimmed {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_':
			b.WriteRune(r)
		case r == '-' || r == '.':
			if b.Len() == 0 {
				b.WriteByte('_')
			} else {
				b.WriteRune(r)
			}
		case r == ':' || r == '/' || r == ' ':
			if b.Len() == 0 {
				b.WriteByte('_')
			} else {
				b.WriteByte('_')
			}
		}
	}
	s := strings.Trim(b.String(), ".-")
	if s == "" || s == "." || s == ".." {
		return ""
	}
	if s[0] == '.' || s[0] == '-' {
		s = "_" + s[1:]
	}
	if len(s) > maxLen {
		sum := sha256.Sum256([]byte(trimmed))
		suffix := "_" + hex.EncodeToString(sum[:4])
		keep := max(1, maxLen-len(suffix))
		s = strings.TrimRight(s[:keep], ".-_") + suffix
	}
	return s
}

func buildSafeResourceID(datasetID, suffix string, used map[string]struct{}) string {
	base := makeSafeIdentifier(datasetID, maxSafeResourceBaseLen)
	if base == "" {
		base = "res"
	}
	cleanSuffix := makeSafeIdentifier(strings.ToLower(suffix), 12)
	candidate := base
	if cleanSuffix != "" {
		candidate = base + "-" + cleanSuffix
	}
	key := strings.ToLower(candidate)
	if _, dup := used[key]; !dup {
		used[key] = struct{}{}
		return candidate
	}
	for n := 2; n < 1000; n++ {
		numbered := candidate + "-" + strconv.Itoa(n)
		if len(numbered) > maxFilterRunes {
			trimBase := makeSafeIdentifier(datasetID, maxSafeResourceBaseLen-6)
			numbered = trimBase + "-" + cleanSuffix + "-" + strconv.Itoa(n)
		}
		nk := strings.ToLower(numbered)
		if _, dup := used[nk]; !dup {
			used[nk] = struct{}{}
			return numbered
		}
	}
	return candidate
}

// --- ArcGIS Hub (DCAT-US 1.1 + Hub Download API v1) Adapter ---

type arcgisDCATFeed struct {
	Dataset []arcgisDCATDataset `json:"dataset"`
}

// flexStringSlice decodes JSON string arrays, single strings (e.g. Esri's `"theme": ""`), or null.
type flexStringSlice []string

func (f *flexStringSlice) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = nil
		return nil
	}
	if trimmed[0] == '[' {
		var list []string
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return err
		}
		*f = list
		return nil
	}
	var single string
	if err := json.Unmarshal(trimmed, &single); err == nil {
		if s := strings.TrimSpace(single); s != "" {
			*f = []string{s}
		} else {
			*f = nil
		}
		return nil
	}
	return nil
}

type arcgisDCATDataset struct {
	Identifier   string                   `json:"identifier"`
	LandingPage  string                   `json:"landingPage"`
	Title        string                   `json:"title"`
	Description  string                   `json:"description"`
	Keyword      flexStringSlice          `json:"keyword"`
	Theme        flexStringSlice          `json:"theme"`
	Issued       string                   `json:"issued"`
	Modified     string                   `json:"modified"`
	License      string                   `json:"license"`
	Publisher    *arcgisDCATPublisher     `json:"publisher"`
	Distribution []arcgisDCATDistribution `json:"distribution"`
}

type arcgisDCATPublisher struct {
	Name string `json:"name"`
}

func (p *arcgisDCATPublisher) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		p.Name = strings.TrimSpace(s)
		return nil
	}
	var obj struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil
	}
	p.Name = strings.TrimSpace(obj.Name)
	return nil
}

type arcgisDCATDistribution struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Format      string `json:"format"`
	MediaType   string `json:"mediaType"`
	DownloadURL string `json:"downloadURL"`
	AccessURL   string `json:"accessURL"`
}

type arcgisHubAdapter struct {
	p     *DataMXProvider
	store indexedCatalogStore
}

func newArcGISHubAdapter(p *DataMXProvider) *arcgisHubAdapter {
	return &arcgisHubAdapter{
		p:     p,
		store: newIndexedCatalogStore(),
	}
}

func (a *arcgisHubAdapter) Platform() string { return PlatformArcGISHub }

func (a *arcgisHubAdapter) loadCatalog(ctx context.Context, portal CKANPortal) (indexedPortalCatalog, error) {
	ttl := a.p.httpClient.CacheTTL()
	if cat, ok := a.store.get(ctx, portal.BaseURL, ttl); ok {
		return cat, nil
	}

	endpoint := strings.TrimRight(portal.BaseURL, "/") + "/api/feed/dcat-us/1.1.json"
	var feed arcgisDCATFeed
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &feed, func() bool { return feed.Dataset != nil }); err != nil {
		return indexedPortalCatalog{}, err
	}

	pkgs := make([]ckanPackage, 0, len(feed.Dataset))
	seenDatasetIDs := make(map[string]struct{}, len(feed.Dataset))
	usedResourceIDs := make(map[string]struct{}, len(feed.Dataset)*4)

	for idx, ds := range feed.Dataset {
		id, hexItemID, layerIdx := extractArcGISIdentifiers(ds.Identifier, ds.LandingPage, idx+1)
		baseID := id
		for n := 2; ; n++ {
			k := strings.ToLower(id)
			if _, dup := seenDatasetIDs[k]; !dup {
				seenDatasetIDs[k] = struct{}{}
				break
			}
			id = makeSafeIdentifier(fmt.Sprintf("%s_%d", baseID, n), maxDatasetIDRunes)
		}

		desc := strings.TrimSpace(ds.Description)
		if desc == "{{description}}" {
			desc = ""
		}
		cleanLicense := cleanWhitespace(stripHTMLTags(ds.License))

		pkg := ckanPackage{
			ID:               id,
			Name:             id,
			Title:            firstNonEmpty(strings.TrimSpace(ds.Title), id),
			Notes:            desc,
			LicenseTitle:     cleanLicense,
			MetadataCreated:  ds.Issued,
			MetadataModified: firstNonEmpty(ds.Modified, ds.Issued),
		}

		if ds.Publisher != nil && strings.TrimSpace(ds.Publisher.Name) != "" {
			pub := strings.TrimSpace(ds.Publisher.Name)
			pkg.Organization = &ckanOrganization{
				Name:  pub,
				Title: pub,
			}
		}

		seenTags := make(map[string]struct{}, len(ds.Keyword)+len(ds.Theme))
		for _, kw := range append(ds.Keyword, ds.Theme...) {
			label := strings.TrimSpace(kw)
			if label == "" {
				continue
			}
			tk := strings.ToLower(label)
			if _, dup := seenTags[tk]; dup {
				continue
			}
			seenTags[tk] = struct{}{}
			pkg.Tags = append(pkg.Tags, ckanTag{Name: label, DisplayName: label})
		}

		hasCSV := false
		hasGeoJSON := false
		hasFeatureService := false
		for _, dist := range ds.Distribution {
			rawURL := normalizeResourceURL(firstNonEmpty(dist.DownloadURL, dist.AccessURL))
			if rawURL == "" {
				continue
			}
			normFmt, suffix := classifyArcGISDistribution(dist.Format, dist.MediaType, dist.Title, rawURL)
			switch normFmt {
			case "CSV":
				hasCSV = true
			case "GEOJSON":
				hasGeoJSON = true
			case "ARCGIS":
				hasFeatureService = true
			}
			resID := buildSafeResourceID(id, suffix, usedResourceIDs)
			pkg.Resources = append(pkg.Resources, ckanResource{
				ID:               resID,
				Name:             firstNonEmpty(strings.TrimSpace(dist.Title), normFmt, resID),
				Format:           normFmt,
				Description:      dist.Description,
				URL:              rawURL,
				MetadataModified: pkg.MetadataModified,
			})
		}

		// Synthesize Hub Download API v1 CSV/GeoJSON links if a FeatureService is published without explicit tabular distributions.
		if hasFeatureService && hexItemID != "" {
			baseHub := strings.TrimRight(portal.BaseURL, "/")
			if !hasCSV {
				if csvURL := sanitizeExternalURL(fmt.Sprintf("%s/api/download/v1/items/%s/csv?layers=%s", baseHub, hexItemID, layerIdx)); csvURL != "" {
					pkg.Resources = append(pkg.Resources, ckanResource{
						ID:               buildSafeResourceID(id, "csv", usedResourceIDs),
						Name:             "CSV (ArcGIS Hub Download)",
						Format:           "CSV",
						URL:              csvURL,
						MetadataModified: pkg.MetadataModified,
					})
				}
			}
			if !hasGeoJSON {
				if gjURL := sanitizeExternalURL(fmt.Sprintf("%s/api/download/v1/items/%s/geojson?layers=%s", baseHub, hexItemID, layerIdx)); gjURL != "" {
					pkg.Resources = append(pkg.Resources, ckanResource{
						ID:               buildSafeResourceID(id, "geojson", usedResourceIDs),
						Name:             "GeoJSON (ArcGIS Hub Download)",
						Format:           "GEOJSON",
						URL:              gjURL,
						MetadataModified: pkg.MetadataModified,
					})
				}
			}
		}

		pkgs = append(pkgs, pkg)
	}

	return a.store.put(portal.BaseURL, ttl, pkgs, nil), nil
}

func extractArcGISIdentifiers(identifier, landingPage string, seq int) (datasetID, hexItemID, layerIdx string) {
	layerIdx = "0"
	if u, err := url.Parse(strings.TrimSpace(identifier)); err == nil {
		q := u.Query()
		if rawID := strings.TrimSpace(q.Get("id")); len(rawID) == 32 && arcgisHexItemIDRx.MatchString(rawID) {
			hexItemID = strings.ToLower(rawID)
		}
		if sub := strings.TrimSpace(q.Get("sublayer")); sub != "" {
			if _, err := strconv.Atoi(sub); err == nil {
				layerIdx = sub
			}
		}
	}

	if u, err := url.Parse(strings.TrimSpace(landingPage)); err == nil {
		seg := strings.TrimSpace(path.Base(strings.TrimRight(u.Path, "/")))
		if seg != "" && seg != "." && seg != "/" {
			if arcgisHexItemIDRx.MatchString(seg) {
				lower := strings.ToLower(seg)
				if hexItemID == "" {
					hexItemID = lower[:32]
				}
				if idx := strings.IndexByte(lower, '_'); idx == 32 && idx+1 < len(lower) {
					layerIdx = lower[idx+1:]
				}
				return lower, hexItemID, layerIdx
			}
			if safe := makeSafeIdentifier(seg, maxDatasetIDRunes); datasetIDRx.MatchString(safe) {
				datasetID = safe
			}
		}
	}

	if datasetID == "" && hexItemID != "" {
		if strings.Contains(identifier, "sublayer=") {
			datasetID = hexItemID + "_" + layerIdx
		} else {
			datasetID = hexItemID
		}
	}
	if datasetID == "" {
		datasetID = makeSafeIdentifier(identifier, maxDatasetIDRunes)
	}
	if datasetID == "" || !datasetIDRx.MatchString(datasetID) {
		datasetID = fmt.Sprintf("arcgis_dataset_%d", seq)
	}
	return datasetID, hexItemID, layerIdx
}

func classifyArcGISDistribution(rawFmt, mediaType, title, rawURL string) (normFmt, suffix string) {
	combined := strings.ToLower(strings.TrimSpace(rawFmt + " " + mediaType + " " + title))
	lowerURL := strings.ToLower(rawURL)
	switch {
	case strings.Contains(combined, "geojson") || strings.Contains(combined, "geo+json") || strings.Contains(lowerURL, "/geojson"):
		return "GEOJSON", "geojson"
	case strings.Contains(combined, "csv") || strings.Contains(lowerURL, "/csv"):
		return "CSV", "csv"
	case strings.Contains(combined, "shapefile") || strings.Contains(combined, "zip") || strings.Contains(lowerURL, "/shapefile"):
		return "ZIP", "zip"
	case strings.Contains(combined, "kml") || strings.Contains(lowerURL, "/kml"):
		return "KML", "kml"
	case strings.Contains(combined, "xlsx") || strings.Contains(combined, "spreadsheetml"):
		return "XLSX", "xlsx"
	case strings.Contains(combined, "geoservice") || strings.Contains(lowerURL, "/featureserver") || strings.Contains(lowerURL, "/mapserver"):
		return "ARCGIS", "rest"
	case strings.Contains(combined, "web page") || strings.Contains(combined, "text/html"):
		return "HTML", "html"
	case strings.Contains(combined, "json"):
		return "JSON", "json"
	default:
		norm := normalizeResourceFormat(firstNonEmpty(rawFmt, mediaType))
		if norm == "" {
			norm = "HTML"
		}
		return norm, strings.ToLower(norm)
	}
}

func (a *arcgisHubAdapter) Search(ctx context.Context, portal CKANPortal, params searchParams) (int, []DatasetSummary, *SearchFacets, error) {
	cat, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return 0, nil, nil, err
	}
	total, summaries, facets := searchIndexedPackages(a.p, portal, cat.pkgs, params)
	return total, summaries, facets, nil
}

func (a *arcgisHubAdapter) GetDataset(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
	cat, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return ckanPackage{}, false, err
	}
	pkg, ok := cat.byID[strings.ToLower(strings.TrimSpace(id))]
	if !ok {
		return ckanPackage{}, true, nil
	}
	return pkg, false, nil
}

func (a *arcgisHubAdapter) GetResource(ctx context.Context, portal CKANPortal, resID string) (ckanResource, bool, error) {
	cat, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return ckanResource{}, false, err
	}
	res, ok := cat.resByID[strings.ToLower(strings.TrimSpace(resID))]
	if !ok {
		return ckanResource{}, true, nil
	}
	return res, false, nil
}

func (a *arcgisHubAdapter) QueryDatastore(_ context.Context, _ CKANPortal, _ ckanResource, _ datastoreQuery) (datastorePage, bool, error) {
	return datastorePage{}, false, nil
}

func (a *arcgisHubAdapter) ListOrganizations(ctx context.Context, portal CKANPortal) ([]OrganizationSummary, error) {
	cat, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return nil, err
	}
	return aggregatePackageOrganizations(portal, cat.pkgs), nil
}
