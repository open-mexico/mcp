package tools

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/open-mexico/mcp-mexico/internal/client"
)

const (
	arcgisRESTFolderConcurrency    = 8
	maxArcGISServiceSlugRunes      = 110 // leaves room for "__l<layer_id>" within 128-rune resourceIDRx
	maxArcGISQueryFetch            = 200
	arcgisRESTFallbackGeoJSONLimit = 100
	arcgisRESTMaxFolders           = 64
	arcgisRESTMaxLayersPerService  = 150
)

var (
	safeArcGISFieldRx      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	arcgisLayerResSuffixRx = regexp.MustCompile(`^(.+)__l([0-9]{1,6})$`)

	arcgisSkippedFolders = map[string]struct{}{
		"utilities": {},
		"imagery":   {},
		"raster":    {},
		"img":       {},
	}

	arcgisFolderTitles = map[string]string{
		"acapulco_guerrero":    "Acapulco, Guerrero",
		"analisis":             "Análisis",
		"atlascapasalcaldias":  "Atlas por Alcaldía",
		"atlascapaspublicas":   "Atlas de Capas Públicas",
		"atlascapasreservadas": "Atlas Capas Reservadas",
		"atlasescenarios":      "Escenarios de Riesgo",
		"atlasestudios":        "Estudios del Atlas",
		"atlasmodulos":         "Módulos del Atlas",
		"atlasonline":          "Atlas en Línea",
		"atlasvobo":            "Vistos Buenos del Atlas",
		"escuelas":             "Escuelas",
		"hospital_seguro":      "Hospital Seguro",
		"hosted":               "Capas Alojadas",
		"metropolitano":        "Metropolitano",
		"sgirpc_semanasanta":   "Operativo Semana Santa",
	}
)

type arcgisRESTError struct {
	Code    int      `json:"code"`
	Message string   `json:"message"`
	Details []string `json:"details"`
}

type arcgisRESTServiceEntry struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type arcgisRESTDirectory struct {
	CurrentVersion float64                  `json:"currentVersion"`
	Folders        []string                 `json:"folders"`
	Services       []arcgisRESTServiceEntry `json:"services"`
	Error          *arcgisRESTError         `json:"error"`
}

type arcgisRESTLayerSummary struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	SubLayerIDs []int  `json:"subLayerIds"`
}

type arcgisRESTServiceMeta struct {
	ServiceDescription string                   `json:"serviceDescription"`
	Description        string                   `json:"description"`
	CopyrightText      string                   `json:"copyrightText"`
	Capabilities       string                   `json:"capabilities"`
	MaxRecordCount     int                      `json:"maxRecordCount"`
	Layers             []arcgisRESTLayerSummary `json:"layers"`
	Tables             []arcgisRESTLayerSummary `json:"tables"`
	Error              *arcgisRESTError         `json:"error"`
}

type arcgisRESTField struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Alias string `json:"alias"`
}

type arcgisRESTLayerMeta struct {
	ID             int               `json:"id"`
	Name           string            `json:"name"`
	Type           string            `json:"type"`
	Description    string            `json:"description"`
	GeometryType   string            `json:"geometryType"`
	Capabilities   string            `json:"capabilities"`
	MaxRecordCount int               `json:"maxRecordCount"`
	Fields         []arcgisRESTField `json:"fields"`
	Error          *arcgisRESTError  `json:"error"`
}

type arcgisRESTFeature struct {
	Attributes map[string]any `json:"attributes"`
}

type arcgisRESTQueryResponse struct {
	Fields                []arcgisRESTField   `json:"fields"`
	Features              []arcgisRESTFeature `json:"features"`
	ExceededTransferLimit bool                `json:"exceededTransferLimit"`
	Error                 *arcgisRESTError    `json:"error"`
}

type arcgisRESTCountResponse struct {
	Count *int             `json:"count"`
	Error *arcgisRESTError `json:"error"`
}

type arcgisRESTServiceRef struct {
	DatasetID   string
	ServiceName string
	ServiceType string
	Folder      string
}

type cachedArcGISRESTCatalog struct {
	cat       indexedPortalCatalog
	svcByID   map[string]arcgisRESTServiceRef
	expiresAt time.Time
}

type arcgisRESTAdapter struct {
	p       *DataMXProvider
	mu      sync.RWMutex
	catalog map[string]cachedArcGISRESTCatalog
}

func newArcGISRESTAdapter(p *DataMXProvider) *arcgisRESTAdapter {
	return &arcgisRESTAdapter{
		p:       p,
		catalog: make(map[string]cachedArcGISRESTCatalog),
	}
}

func (a *arcgisRESTAdapter) Platform() string { return PlatformArcGISREST }

func isArcGISAuthError(errObj *arcgisRESTError) bool {
	if errObj == nil {
		return false
	}
	switch errObj.Code {
	case 401, 403, 498, 499:
		return true
	default:
		return false
	}
}

func isArcGISNotFoundError(errObj *arcgisRESTError) bool {
	if errObj == nil {
		return false
	}
	if errObj.Code == 404 {
		return true
	}
	msg := strings.ToLower(errObj.Message)
	return errObj.Code == 400 && (strings.Contains(msg, "invalid url") || strings.Contains(msg, "not found") || strings.Contains(msg, "unable to find"))
}

func arcgisServiceBaseURL(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(strings.ToLower(trimmed), "/rest/services") {
		return trimmed
	}
	return trimmed + "/arcgis/rest/services"
}

func escapeArcGISPathSegments(rawPath string) (string, bool) {
	cleaned := strings.Trim(strings.TrimSpace(rawPath), "/")
	if cleaned == "" {
		return "", false
	}
	parts := strings.Split(cleaned, "/")
	escaped := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." || strings.ContainsAny(seg, "\\?#\r\n") {
			return "", false
		}
		escaped = append(escaped, url.PathEscape(seg))
	}
	return strings.Join(escaped, "/"), true
}

func buildArcGISServiceURL(baseURL, serviceName, serviceType string) string {
	escapedName, ok := escapeArcGISPathSegments(serviceName)
	if !ok {
		return ""
	}
	st := strings.TrimSpace(serviceType)
	if st != "FeatureServer" && st != "MapServer" {
		return ""
	}
	return sanitizeExternalURL(arcgisServiceBaseURL(baseURL) + "/" + escapedName + "/" + st)
}

func buildArcGISLayerFallbackURL(serviceURL string, layerID int) string {
	if serviceURL == "" || layerID < 0 {
		return ""
	}
	q := url.Values{}
	q.Set("where", "1=1")
	q.Set("outFields", "*")
	q.Set("returnGeometry", "false")
	q.Set("resultRecordCount", strconv.Itoa(arcgisRESTFallbackGeoJSONLimit))
	q.Set("f", "geojson")
	return sanitizeExternalURL(fmt.Sprintf("%s/%d/query?%s", serviceURL, layerID, q.Encode()))
}

func makeArcGISDatasetID(serviceName string, idx int) string {
	rawSlug := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(serviceName), "/", "__"))
	id := makeSafeIdentifier(rawSlug, maxArcGISServiceSlugRunes)
	if id == "" || !datasetIDRx.MatchString(id) {
		return fmt.Sprintf("arcgis_service_%d", idx+1)
	}
	if len([]rune(rawSlug)) > maxArcGISServiceSlugRunes {
		sum := sha256.Sum256([]byte(rawSlug))
		suffix := "_" + hex.EncodeToString(sum[:4])
		base := makeSafeIdentifier(rawSlug, maxArcGISServiceSlugRunes-len(suffix))
		if base != "" {
			id = base + suffix
		}
	}
	return id
}

func makeArcGISLayerResourceID(datasetID string, layerID int) string {
	return fmt.Sprintf("%s__l%d", datasetID, layerID)
}

func parseArcGISLayerResourceID(resID string) (datasetID string, layerID int, ok bool) {
	m := arcgisLayerResSuffixRx.FindStringSubmatch(strings.TrimSpace(resID))
	if len(m) != 3 {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil || n < 0 {
		return "", 0, false
	}
	return strings.ToLower(strings.TrimSpace(m[1])), n, true
}

func humanizeArcGISFolder(folder string) string {
	cleaned := strings.TrimSpace(folder)
	if cleaned == "" {
		return "Servicios Raíz"
	}
	if mapped, ok := arcgisFolderTitles[strings.ToLower(cleaned)]; ok {
		return mapped
	}
	return humanizeArcGISName(cleaned)
}

func humanizeArcGISName(raw string) string {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return ""
	}
	// Insert spaces at camelCase transitions (e.g. AtlasCapasPublicas -> Atlas Capas Publicas).
	var b strings.Builder
	runes := []rune(cleaned)
	for i, r := range runes {
		if r == '_' || r == '-' || r == '/' {
			b.WriteByte(' ')
			continue
		}
		if i > 0 && unicode.IsUpper(r) && unicode.IsLower(runes[i-1]) {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	words := strings.Fields(b.String())
	return strings.Join(words, " ")
}

func arcgisServiceCapabilitiesAllowQuery(caps string) bool {
	trimmed := strings.TrimSpace(caps)
	if trimmed == "" {
		return true
	}
	for _, part := range strings.Split(trimmed, ",") {
		if strings.EqualFold(strings.TrimSpace(part), "query") {
			return true
		}
	}
	return false
}

func (a *arcgisRESTAdapter) loadCatalog(ctx context.Context, portal CKANPortal) (cachedArcGISRESTCatalog, error) {
	ttl := a.p.httpClient.CacheTTL()
	now := time.Now()
	if ttl > 0 {
		a.mu.RLock()
		entry, ok := a.catalog[portal.BaseURL]
		a.mu.RUnlock()
		if ok && now.Before(entry.expiresAt) {
			client.RecordCacheStatus(ctx, true)
			return entry, nil
		}
	}

	svcRoot := arcgisServiceBaseURL(portal.BaseURL)
	var rootDir arcgisRESTDirectory
	if _, err := a.p.httpClient.GetJSONConditional(ctx, svcRoot+"?f=pjson", &rootDir, func() bool {
		return rootDir.Error == nil
	}); err != nil {
		return cachedArcGISRESTCatalog{}, err
	}
	if rootDir.Error != nil {
		if isArcGISAuthError(rootDir.Error) {
			return cachedArcGISRESTCatalog{}, &portalAPIError{portal: portal.ID, message: "el directorio ArcGIS REST requiere autenticación"}
		}
		return cachedArcGISRESTCatalog{}, &portalAPIError{
			portal:  portal.ID,
			message: truncateText(cleanWhitespace(sanitizeUntrustedText(rootDir.Error.Message, false)), maxCKANErrorRunes),
		}
	}

	type rawSvc struct {
		folder string
		entry  arcgisRESTServiceEntry
	}

	var collected []rawSvc
	for _, svc := range rootDir.Services {
		collected = append(collected, rawSvc{folder: "", entry: svc})
	}

	// Filter candidate folders and cap count to prevent unbounded fan-out.
	folders := make([]string, 0, min(len(rootDir.Folders), arcgisRESTMaxFolders))
	for _, f := range rootDir.Folders {
		trimmed := strings.TrimSpace(f)
		if trimmed == "" {
			continue
		}
		if _, skip := arcgisSkippedFolders[strings.ToLower(trimmed)]; skip {
			continue
		}
		if _, ok := escapeArcGISPathSegments(trimmed); !ok {
			continue
		}
		folders = append(folders, trimmed)
		if len(folders) >= arcgisRESTMaxFolders {
			break
		}
	}

	// Fetch public folders concurrently with bounded workers.
	if len(folders) > 0 {
		type folderResult struct {
			folder   string
			services []arcgisRESTServiceEntry
		}
		results := make([]folderResult, len(folders))
		sem := make(chan struct{}, min(arcgisRESTFolderConcurrency, len(folders)))
		var wg sync.WaitGroup
		for i, folder := range folders {
			wg.Add(1)
			go func(idx int, fName string) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					return
				}
				defer func() { <-sem }()

				escFolder, ok := escapeArcGISPathSegments(fName)
				if !ok {
					return
				}
				var dir arcgisRESTDirectory
				_, err := a.p.httpClient.GetJSONConditional(ctx, svcRoot+"/"+escFolder+"?f=pjson", &dir, func() bool {
					return dir.Error == nil
				})
				if err != nil || dir.Error != nil {
					// Skip auth-protected (499/498) or transiently failing individual folders without failing the catalog.
					return
				}
				results[idx] = folderResult{folder: fName, services: dir.Services}
			}(i, folder)
		}
		wg.Wait()
		for _, r := range results {
			for _, svc := range r.services {
				collected = append(collected, rawSvc{folder: r.folder, entry: svc})
			}
		}
	}

	// Filter to FeatureServer/MapServer and deduplicate pairs (preferring FeatureServer over MapServer).
	type dedupSvc struct {
		folder      string
		serviceName string
		serviceType string
	}
	byName := make(map[string]int, len(collected))
	deduped := make([]dedupSvc, 0, len(collected))
	for _, item := range collected {
		st := strings.TrimSpace(item.entry.Type)
		if st != "FeatureServer" && st != "MapServer" {
			continue
		}
		name := strings.TrimSpace(item.entry.Name)
		if name == "" {
			continue
		}
		if _, ok := escapeArcGISPathSegments(name); !ok {
			continue
		}
		key := strings.ToLower(name)
		if pos, exists := byName[key]; exists {
			if deduped[pos].serviceType != "FeatureServer" && st == "FeatureServer" {
				deduped[pos].serviceType = st
			}
			continue
		}
		byName[key] = len(deduped)
		deduped = append(deduped, dedupSvc{
			folder:      item.folder,
			serviceName: name,
			serviceType: st,
		})
	}

	pkgs := make([]ckanPackage, 0, len(deduped))
	svcByID := make(map[string]arcgisRESTServiceRef, len(deduped))
	seenDatasetIDs := make(map[string]struct{}, len(deduped))
	usedResIDs := make(map[string]struct{}, len(deduped))

	for idx, svc := range deduped {
		id := makeArcGISDatasetID(svc.serviceName, idx)
		baseID := id
		for n := 2; ; n++ {
			k := strings.ToLower(id)
			if _, dup := seenDatasetIDs[k]; !dup {
				seenDatasetIDs[k] = struct{}{}
				break
			}
			suffix := fmt.Sprintf("_%d", n)
			id = makeSafeIdentifier(baseID, maxArcGISServiceSlugRunes-len(suffix)) + suffix
		}

		bareName := svc.serviceName
		if slash := strings.LastIndexByte(bareName, '/'); slash >= 0 && slash+1 < len(bareName) {
			bareName = bareName[slash+1:]
		}
		title := firstNonEmpty(humanizeArcGISName(bareName), bareName, id)
		folderTitle := humanizeArcGISFolder(svc.folder)

		orgSlug := firstNonEmpty(makeSafeIdentifier(svc.folder, maxFilterRunes), "servicios_raiz")
		org := &ckanOrganization{
			Name:  orgSlug,
			Title: folderTitle,
		}

		tags := []ckanTag{
			{Name: "arcgis", DisplayName: "arcgis"},
			{Name: "geoespacial", DisplayName: "geoespacial"},
		}
		if svc.folder != "" {
			tags = append(tags, ckanTag{Name: orgSlug, DisplayName: folderTitle})
		}

		svcURL := buildArcGISServiceURL(portal.BaseURL, svc.serviceName, svc.serviceType)
		var resources []ckanResource
		if svcURL != "" {
			resources = append(resources, ckanResource{
				ID:          buildSafeResourceID(id, "json", usedResIDs),
				Name:        title + " (Directorio ArcGIS REST)",
				Format:      "JSON",
				Description: "Metadatos del servicio ArcGIS REST. Usa obtener_conjunto_datos para listar sus capas tabulares consultables.",
				URL:         svcURL + "?f=pjson",
			})
		}

		notes := fmt.Sprintf("Servicio geoespacial ArcGIS REST (%s) en la carpeta %s. Consulta obtener_conjunto_datos con id %s:%s para ver las capas y tablas disponibles.", svc.serviceType, folderTitle, portal.ID, id)

		pkgs = append(pkgs, ckanPackage{
			ID:           id,
			Name:         id,
			Title:        title,
			Notes:        notes,
			Organization: org,
			Tags:         tags,
			Resources:    resources,
		})
		svcByID[strings.ToLower(id)] = arcgisRESTServiceRef{
			DatasetID:   id,
			ServiceName: svc.serviceName,
			ServiceType: svc.serviceType,
			Folder:      svc.folder,
		}
	}

	var tmpStore indexedCatalogStore
	cat := tmpStore.put(portal.BaseURL, 0, pkgs, nil)
	entry := cachedArcGISRESTCatalog{
		cat:       cat,
		svcByID:   svcByID,
		expiresAt: now.Add(ttl),
	}
	if ttl > 0 {
		a.mu.Lock()
		if len(a.catalog) >= maxIndexedPortalCaches {
			clear(a.catalog)
		}
		a.catalog[portal.BaseURL] = entry
		a.mu.Unlock()
	}
	return entry, nil
}

func (a *arcgisRESTAdapter) Search(ctx context.Context, portal CKANPortal, params searchParams) (int, []DatasetSummary, *SearchFacets, error) {
	cached, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return 0, nil, nil, err
	}
	total, summaries, facets := searchIndexedPackages(a.p, portal, cached.cat.pkgs, params)
	return total, summaries, facets, nil
}

func (a *arcgisRESTAdapter) GetDataset(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
	cached, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return ckanPackage{}, false, err
	}
	key := strings.ToLower(strings.TrimSpace(id))
	pkg, ok := cached.cat.byID[key]
	if !ok {
		return ckanPackage{}, true, nil
	}
	ref, hasRef := cached.svcByID[strings.ToLower(pkg.ID)]
	if !hasRef {
		return pkg, false, nil
	}

	svcURL := buildArcGISServiceURL(portal.BaseURL, ref.ServiceName, ref.ServiceType)
	if svcURL == "" {
		return pkg, false, nil
	}

	var meta arcgisRESTServiceMeta
	if _, err := a.p.httpClient.GetJSONConditional(ctx, svcURL+"?f=pjson", &meta, func() bool {
		return meta.Error == nil
	}); err != nil {
		return ckanPackage{}, false, err
	}
	if meta.Error != nil {
		if isArcGISNotFoundError(meta.Error) {
			return ckanPackage{}, true, nil
		}
		if isArcGISAuthError(meta.Error) {
			return ckanPackage{}, false, &portalAPIError{portal: portal.ID, message: "el servicio requiere autenticación en el servidor ArcGIS"}
		}
		return ckanPackage{}, false, &portalAPIError{
			portal:  portal.ID,
			message: truncateText(cleanWhitespace(sanitizeUntrustedText(meta.Error.Message, false)), maxCKANErrorRunes),
		}
	}

	enriched := pkg
	var descParts []string
	if d := strings.TrimSpace(stripHTMLTags(meta.ServiceDescription)); d != "" {
		descParts = append(descParts, d)
	}
	if d := strings.TrimSpace(stripHTMLTags(meta.Description)); d != "" && (len(descParts) == 0 || !strings.EqualFold(descParts[0], d)) {
		descParts = append(descParts, d)
	}
	if c := strings.TrimSpace(stripHTMLTags(meta.CopyrightText)); c != "" {
		descParts = append(descParts, "Fuente/Copyright: "+c)
	}
	if len(descParts) > 0 {
		enriched.Notes = strings.Join(descParts, " ")
	}

	canQuery := arcgisServiceCapabilitiesAllowQuery(meta.Capabilities)
	resources := make([]ckanResource, 0, min(len(meta.Layers)+len(meta.Tables), arcgisRESTMaxLayersPerService)+1)
	appendLayer := func(l arcgisRESTLayerSummary, isTable bool) {
		if len(resources) >= arcgisRESTMaxLayersPerService {
			return
		}
		// Skip group layers (they have subLayerIds and are not directly queryable).
		if len(l.SubLayerIDs) > 0 || l.ID < 0 {
			return
		}
		resID := makeArcGISLayerResourceID(pkg.ID, l.ID)
		if !resourceIDRx.MatchString(resID) {
			return
		}
		layerName := firstNonEmpty(strings.TrimSpace(l.Name), fmt.Sprintf("Capa %d", l.ID))
		fmtLabel := "GEOJSON"
		desc := fmt.Sprintf("Capa vectorial ArcGIS REST (ID %d) consultable tabularmente vía DataStore y GeoJSON.", l.ID)
		if isTable {
			fmtLabel = "JSON"
			desc = fmt.Sprintf("Tabla de atributos ArcGIS REST (ID %d) consultable vía DataStore.", l.ID)
		}
		resources = append(resources, ckanResource{
			ID:              resID,
			Name:            layerName,
			Format:          fmtLabel,
			Description:     desc,
			URL:             buildArcGISLayerFallbackURL(svcURL, l.ID),
			DatastoreActive: canQuery,
		})
	}

	for _, l := range meta.Layers {
		appendLayer(l, false)
	}
	for _, t := range meta.Tables {
		appendLayer(t, true)
	}
	if len(resources) == 0 {
		resources = pkg.Resources
	}
	enriched.Resources = resources
	return enriched, false, nil
}

func (a *arcgisRESTAdapter) fetchLayerMeta(ctx context.Context, portal CKANPortal, svcURL string, layerID int) (arcgisRESTLayerMeta, bool, error) {
	endpoint := fmt.Sprintf("%s/%d?f=pjson", svcURL, layerID)
	var meta arcgisRESTLayerMeta
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &meta, func() bool {
		return meta.Error == nil
	}); err != nil {
		return arcgisRESTLayerMeta{}, false, err
	}
	if meta.Error != nil {
		if isArcGISNotFoundError(meta.Error) {
			return arcgisRESTLayerMeta{}, true, nil
		}
		if isArcGISAuthError(meta.Error) {
			return arcgisRESTLayerMeta{}, false, &portalAPIError{portal: portal.ID, message: "la capa requiere autenticación en el servidor ArcGIS"}
		}
		return arcgisRESTLayerMeta{}, false, &portalAPIError{
			portal:  portal.ID,
			message: truncateText(cleanWhitespace(sanitizeUntrustedText(meta.Error.Message, false)), maxCKANErrorRunes),
		}
	}
	return meta, false, nil
}

func (a *arcgisRESTAdapter) GetResource(ctx context.Context, portal CKANPortal, resID string) (ckanResource, bool, error) {
	cached, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return ckanResource{}, false, err
	}

	// Direct match for service-level metadata resource.
	if res, ok := cached.cat.resByID[strings.ToLower(strings.TrimSpace(resID))]; ok {
		return res, false, nil
	}

	datasetID, layerID, ok := parseArcGISLayerResourceID(resID)
	if !ok {
		return ckanResource{}, true, nil
	}
	ref, ok := cached.svcByID[datasetID]
	if !ok {
		return ckanResource{}, true, nil
	}
	svcURL := buildArcGISServiceURL(portal.BaseURL, ref.ServiceName, ref.ServiceType)
	if svcURL == "" {
		return ckanResource{}, true, nil
	}

	meta, notFound, err := a.fetchLayerMeta(ctx, portal, svcURL, layerID)
	if err != nil || notFound {
		return ckanResource{}, notFound, err
	}
	if strings.EqualFold(strings.TrimSpace(meta.Type), "Group Layer") {
		return ckanResource{}, true, nil
	}

	fmtLabel := "GEOJSON"
	if strings.EqualFold(strings.TrimSpace(meta.Type), "Table") || strings.TrimSpace(meta.GeometryType) == "" {
		fmtLabel = "JSON"
	}
	name := firstNonEmpty(strings.TrimSpace(meta.Name), fmt.Sprintf("Capa %d", layerID))
	desc := strings.TrimSpace(stripHTMLTags(meta.Description))
	if desc == "" {
		desc = fmt.Sprintf("Capa ArcGIS REST (ID %d) del servicio %s.", layerID, ref.ServiceName)
	}

	return ckanResource{
		ID:              makeArcGISLayerResourceID(ref.DatasetID, layerID),
		Name:            name,
		Format:          fmtLabel,
		Description:     desc,
		URL:             buildArcGISLayerFallbackURL(svcURL, layerID),
		DatastoreActive: arcgisServiceCapabilitiesAllowQuery(meta.Capabilities),
	}, false, nil
}

func isArcGISNumericFieldType(ft string) bool {
	switch ft {
	case "esriFieldTypeOID", "esriFieldTypeInteger", "esriFieldTypeSmallInteger", "esriFieldTypeDouble", "esriFieldTypeSingle":
		return true
	default:
		return false
	}
}

func isArcGISIntegerFieldType(ft string) bool {
	switch ft {
	case "esriFieldTypeOID", "esriFieldTypeInteger", "esriFieldTypeSmallInteger":
		return true
	default:
		return false
	}
}

func buildArcGISWhereClause(filters map[string]string, canonicalField, fieldType map[string]string) (where string, unpushed map[string]string, err error) {
	if len(filters) == 0 {
		return "1=1", nil, nil
	}
	keys := make([]string, 0, len(filters))
	for k := range filters {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	clauses := make([]string, 0, len(keys))
	for _, rawCol := range keys {
		val := strings.TrimSpace(filters[rawCol])
		lower := strings.ToLower(strings.TrimSpace(rawCol))
		canon, exists := canonicalField[lower]
		if !exists || !safeArcGISFieldRx.MatchString(canon) {
			if unpushed == nil {
				unpushed = make(map[string]string)
			}
			unpushed[rawCol] = val
			continue
		}
		ft := fieldType[lower]
		switch {
		case isArcGISIntegerFieldType(ft):
			n, parseErr := strconv.ParseInt(val, 10, 64)
			if parseErr != nil {
				return "", nil, fmt.Errorf("el filtro para la columna numérica %q requiere un entero válido", canon)
			}
			clauses = append(clauses, fmt.Sprintf("%s = %d", canon, n))
		case isArcGISNumericFieldType(ft):
			f, parseErr := strconv.ParseFloat(val, 64)
			if parseErr != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return "", nil, fmt.Errorf("el filtro para la columna numérica %q requiere un número válido", canon)
			}
			clauses = append(clauses, fmt.Sprintf("%s = %s", canon, strconv.FormatFloat(f, 'f', -1, 64)))
		case ft == "esriFieldTypeString":
			for _, r := range val {
				if unicode.IsControl(r) && r != ' ' {
					return "", nil, fmt.Errorf("el valor del filtro para %q contiene caracteres de control no permitidos", canon)
				}
			}
			escaped := strings.ReplaceAll(val, "'", "''")
			clauses = append(clauses, fmt.Sprintf("%s = '%s'", canon, escaped))
		default:
			if unpushed == nil {
				unpushed = make(map[string]string)
			}
			unpushed[rawCol] = val
		}
	}
	if len(clauses) == 0 {
		return "1=1", unpushed, nil
	}
	return strings.Join(clauses, " AND "), unpushed, nil
}

func formatArcGISDateValue(v any) any {
	var ms int64
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return v
		}
		ms = int64(n)
	case int64:
		ms = n
	case json.Number:
		parsed, err := n.Int64()
		if err != nil {
			return v
		}
		ms = parsed
	default:
		return v
	}
	t := time.UnixMilli(ms).UTC()
	if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 && t.Nanosecond() == 0 {
		return t.Format("2006-01-02")
	}
	return t.Format(time.RFC3339)
}

func (a *arcgisRESTAdapter) QueryDatastore(ctx context.Context, portal CKANPortal, res ckanResource, q datastoreQuery) (datastorePage, bool, error) {
	if !res.DatastoreActive {
		return datastorePage{}, false, nil
	}
	datasetID, layerID, ok := parseArcGISLayerResourceID(res.ID)
	if !ok {
		return datastorePage{}, false, nil
	}
	cached, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return datastorePage{}, true, err
	}
	ref, ok := cached.svcByID[datasetID]
	if !ok {
		return datastorePage{}, false, nil
	}
	svcURL := buildArcGISServiceURL(portal.BaseURL, ref.ServiceName, ref.ServiceType)
	if svcURL == "" {
		return datastorePage{}, false, nil
	}

	layerMeta, notFound, err := a.fetchLayerMeta(ctx, portal, svcURL, layerID)
	if err != nil {
		return datastorePage{}, true, err
	}
	if notFound || !arcgisServiceCapabilitiesAllowQuery(layerMeta.Capabilities) {
		return datastorePage{}, false, nil
	}

	canonicalField := make(map[string]string, len(layerMeta.Fields))
	fieldType := make(map[string]string, len(layerMeta.Fields))
	dateFields := make(map[string]struct{})
	schemaOrder := make([]string, 0, len(layerMeta.Fields))
	for _, f := range layerMeta.Fields {
		if f.Name == "" || f.Type == "esriFieldTypeGeometry" || f.Type == "esriFieldTypeBlob" || f.Type == "esriFieldTypeRaster" {
			continue
		}
		lower := strings.ToLower(f.Name)
		canonicalField[lower] = f.Name
		fieldType[lower] = f.Type
		schemaOrder = append(schemaOrder, f.Name)
		if f.Type == "esriFieldTypeDate" {
			dateFields[f.Name] = struct{}{}
		}
	}

	whereClause, unpushedFilters, whereErr := buildArcGISWhereClause(q.Filters, canonicalField, fieldType)
	if whereErr != nil {
		return datastorePage{}, true, &portalAPIError{portal: portal.ID, message: whereErr.Error()}
	}

	// Determine outFields using strict schema allowlist.
	outFields := "*"
	projectedCols := make([]string, 0, len(q.Fields))
	if len(q.Fields) > 0 {
		for _, reqField := range q.Fields {
			canon, exists := canonicalField[strings.ToLower(strings.TrimSpace(reqField))]
			if !exists || !safeArcGISFieldRx.MatchString(canon) {
				return datastorePage{}, true, &portalAPIError{
					portal:  portal.ID,
					message: fmt.Sprintf("la columna solicitada %q no existe en la capa %s", reqField, layerMeta.Name),
				}
			}
			projectedCols = append(projectedCols, canon)
		}
		outFields = strings.Join(projectedCols, ",")
	}

	// Determine safe orderByFields against schema allowlist.
	orderBy := ""
	sortCol := ""
	sortDesc := false
	if strings.TrimSpace(q.SortExpr) != "" {
		parts := strings.Fields(q.SortExpr)
		if len(parts) >= 1 {
			if canon, exists := canonicalField[strings.ToLower(parts[0])]; exists && safeArcGISFieldRx.MatchString(canon) {
				sortCol = canon
				dir := "ASC"
				if len(parts) >= 2 && strings.EqualFold(parts[1], "desc") {
					dir = "DESC"
					sortDesc = true
				}
				orderBy = canon + " " + dir
			}
		}
	}

	needsInMemory := strings.TrimSpace(q.Query) != "" || len(unpushedFilters) > 0 || (q.Distinct && len(projectedCols) == 0)

	maxRec := layerMeta.MaxRecordCount
	if maxRec <= 0 || maxRec > maxArcGISQueryFetch {
		maxRec = maxArcGISQueryFetch
	}

	reqLimit := q.Limit
	if reqLimit <= 0 {
		reqLimit = defaultQueryRowsLimit
	}
	reqOffset := q.Offset
	if reqOffset < 0 {
		reqOffset = 0
	}

	params := url.Values{}
	params.Set("where", whereClause)
	params.Set("outFields", outFields)
	params.Set("returnGeometry", "false")
	params.Set("f", "json")
	if orderBy != "" && !needsInMemory {
		params.Set("orderByFields", orderBy)
	}
	if q.Distinct && len(projectedCols) > 0 && !needsInMemory {
		params.Set("returnDistinctValues", "true")
	}
	if needsInMemory {
		// Fetch full attributes when free-text query or unpushed filters must inspect columns.
		if len(unpushedFilters) > 0 || strings.TrimSpace(q.Query) != "" {
			params.Set("outFields", "*")
		}
		params.Set("resultRecordCount", strconv.Itoa(maxRec))
	} else {
		params.Set("resultRecordCount", strconv.Itoa(min(reqLimit, maxRec)))
		if reqOffset > 0 {
			params.Set("resultOffset", strconv.Itoa(reqOffset))
		}
	}

	queryBase := fmt.Sprintf("%s/%d/query", svcURL, layerID)
	var qResp arcgisRESTQueryResponse
	if _, err := a.p.httpClient.GetJSONConditional(ctx, queryBase+"?"+params.Encode(), &qResp, func() bool {
		return qResp.Error == nil
	}); err != nil {
		return datastorePage{}, true, err
	}
	if qResp.Error != nil {
		if isArcGISAuthError(qResp.Error) {
			return datastorePage{}, true, &portalAPIError{portal: portal.ID, message: "la capa requiere autenticación en el servidor ArcGIS"}
		}
		return datastorePage{}, true, &portalAPIError{
			portal:  portal.ID,
			message: truncateText(cleanWhitespace(sanitizeUntrustedText(qResp.Error.Message, false)), maxCKANErrorRunes),
		}
	}

	// Build ordered column list.
	var rawCols []string
	switch {
	case len(projectedCols) > 0:
		rawCols = projectedCols
	case len(qResp.Fields) > 0:
		for _, f := range qResp.Fields {
			if f.Name != "" {
				rawCols = append(rawCols, f.Name)
			}
		}
	case len(schemaOrder) > 0:
		rawCols = schemaOrder
	case len(qResp.Features) > 0:
		for k := range qResp.Features[0].Attributes {
			rawCols = append(rawCols, k)
		}
		slices.Sort(rawCols)
	}

	records := make([]map[string]any, 0, len(qResp.Features))
	for _, feat := range qResp.Features {
		if feat.Attributes == nil {
			continue
		}
		rec := make(map[string]any, len(feat.Attributes))
		for k, v := range feat.Attributes {
			if _, isDate := dateFields[k]; isDate && v != nil {
				rec[k] = formatArcGISDateValue(v)
			} else {
				rec[k] = v
			}
		}
		records = append(records, rec)
	}

	var (
		notices []string
		total   int
	)

	if needsInMemory {
		if qResp.ExceededTransferLimit {
			notices = append(notices, fmt.Sprintf("Filtrado en memoria aplicado sobre una muestra acotada de %d registros de la capa ArcGIS.", len(records)))
		}
		needle := foldSearchText(strings.TrimSpace(q.Query))
		filtered := make([]map[string]any, 0, len(records))
		for _, rec := range records {
			if len(unpushedFilters) > 0 && !arcgisRecordMatchesFilters(rec, unpushedFilters) {
				continue
			}
			if needle != "" && !arcgisRecordMatchesQuery(rec, needle) {
				continue
			}
			filtered = append(filtered, rec)
		}
		if sortCol != "" {
			slices.SortStableFunc(filtered, func(a, b map[string]any) int {
				cmpVal := cmp.Compare(foldSearchText(stringifyValue(a[sortCol])), foldSearchText(stringifyValue(b[sortCol])))
				if sortDesc {
					return -cmpVal
				}
				return cmpVal
			})
		}
		if q.Distinct {
			seen := make(map[string]struct{}, len(filtered))
			dedup := make([]map[string]any, 0, len(filtered))
			for _, rec := range filtered {
				var kb strings.Builder
				for _, col := range rawCols {
					kb.WriteString(stringifyValue(rec[col]))
					kb.WriteByte('\x1f')
				}
				key := kb.String()
				if _, dup := seen[key]; dup {
					continue
				}
				seen[key] = struct{}{}
				dedup = append(dedup, rec)
			}
			filtered = dedup
		}
		total = len(filtered)
		if reqOffset >= total {
			records = []map[string]any{}
		} else {
			end := min(reqOffset+reqLimit, total)
			records = filtered[reqOffset:end]
		}
	} else {
		// Query exact total count when not using distinct pushdown.
		if !q.Distinct {
			countParams := url.Values{}
			countParams.Set("where", whereClause)
			countParams.Set("returnCountOnly", "true")
			countParams.Set("f", "json")
			var cResp arcgisRESTCountResponse
			if _, cErr := a.p.httpClient.GetJSONConditional(ctx, queryBase+"?"+countParams.Encode(), &cResp, func() bool {
				return cResp.Error == nil && cResp.Count != nil
			}); cErr == nil && cResp.Error == nil && cResp.Count != nil {
				total = *cResp.Count
			} else if qResp.ExceededTransferLimit {
				total = reqOffset + len(records) + 1
			} else {
				total = reqOffset + len(records)
			}
		} else if qResp.ExceededTransferLimit {
			total = reqOffset + len(records) + 1
		} else {
			total = reqOffset + len(records)
		}
	}

	return datastorePage{
		RawColumns: rawCols,
		Records:    records,
		Total:      total,
		Notices:    notices,
	}, true, nil
}

func arcgisRecordMatchesFilters(rec map[string]any, filters map[string]string) bool {
	for rawCol, expected := range filters {
		expFold := foldSearchText(expected)
		matched := false
		for k, v := range rec {
			if strings.EqualFold(k, rawCol) {
				if foldSearchText(stringifyValue(v)) == expFold {
					matched = true
				}
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func arcgisRecordMatchesQuery(rec map[string]any, needle string) bool {
	for _, v := range rec {
		if strings.Contains(foldSearchText(stringifyValue(v)), needle) {
			return true
		}
	}
	return false
}

func (a *arcgisRESTAdapter) ListOrganizations(ctx context.Context, portal CKANPortal) ([]OrganizationSummary, error) {
	cached, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return nil, err
	}
	return aggregatePackageOrganizations(portal, cached.cat.pkgs), nil
}
