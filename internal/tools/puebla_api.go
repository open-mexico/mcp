package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/open-mexico/mcp-mexico/internal/client"
)

const (
	spedPageSize = 100
	spedMaxPages = 10
)

// --- SEI Puebla (Fichas Municipales OpenAPI 3.0.3 + XLSX Open Data Exports) ---

type seiMetadataResponse struct {
	Success bool `json:"success"`
	Data    struct {
		Dimensiones []seiDimension `json:"dimensiones"`
		Indicadores []seiIndicador `json:"indicadores"`
	} `json:"data"`
}

type seiDimension struct {
	ID            int           `json:"id"`
	Nombre        string        `json:"nombre"`
	NombreTecnico string        `json:"nombre_tecnico"`
	CreatedAt     string        `json:"created_at"`
	UpdatedAt     string        `json:"updated_at"`
	Tematicas     []seiTematica `json:"tematicas"`
}

type seiTematica struct {
	ID            int    `json:"id"`
	DimensionID   int    `json:"dimension_id"`
	Nombre        string `json:"nombre"`
	NombreTecnico string `json:"nombre_tecnico"`
}

type seiIndicadoresResponse struct {
	Success bool           `json:"success"`
	Data    []seiIndicador `json:"data"`
}

type seiIndicador struct {
	ID             int    `json:"id"`
	TematicaID     int    `json:"tematica_id"`
	NombreAmigable string `json:"nombre_amigable"`
	NombreTecnico  string `json:"nombre_tecnico"`
	Descripcion    string `json:"descripcion"`
	Fuente         string `json:"fuente"`
	MetodoCalculo  string `json:"metodo_calculo"`
	TipoDato       string `json:"tipo_dato"`
	Periodicidad   string `json:"periodicidad"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

type pueblaSEIAdapter struct {
	p     *DataMXProvider
	store indexedCatalogStore
}

func newPueblaSEIAdapter(p *DataMXProvider) *pueblaSEIAdapter {
	return &pueblaSEIAdapter{
		p:     p,
		store: newIndexedCatalogStore(),
	}
}

func (a *pueblaSEIAdapter) Platform() string { return PlatformPueblaSEI }

func (a *pueblaSEIAdapter) loadCatalog(ctx context.Context, portal CKANPortal) (indexedPortalCatalog, error) {
	ttl := a.p.httpClient.CacheTTL()
	if cat, ok := a.store.get(ctx, portal.BaseURL, ttl); ok {
		return cat, nil
	}

	base := strings.TrimRight(portal.BaseURL, "/")
	var metaResp seiMetadataResponse
	if _, err := a.p.httpClient.GetJSONConditional(ctx, base+"/api/v1/metadata", &metaResp, func() bool { return metaResp.Success }); err != nil {
		return indexedPortalCatalog{}, err
	}

	indicadores := metaResp.Data.Indicadores
	if len(indicadores) == 0 {
		var indResp seiIndicadoresResponse
		if _, err := a.p.httpClient.GetJSONConditional(ctx, base+"/api/v1/indicadores", &indResp, func() bool { return indResp.Success }); err == nil {
			indicadores = indResp.Data
		}
	}

	dimByID := make(map[int]seiDimension, len(metaResp.Data.Dimensiones))
	temByID := make(map[int]seiTematica)
	latestModified := ""
	for _, d := range metaResp.Data.Dimensiones {
		dimByID[d.ID] = d
		if d.UpdatedAt > latestModified {
			latestModified = d.UpdatedAt
		}
		for _, t := range d.Tematicas {
			temByID[t.ID] = t
		}
	}

	usedResIDs := make(map[string]struct{})
	pkgs := make([]ckanPackage, 0, 7+len(indicadores))

	// 1. Official bulk open-data catalog tables published by CEIGEP / SEI Puebla.
	staticCatalogs := []struct {
		slug     string
		title    string
		desc     string
		jsonPath string
		tag      string
	}{
		{"municipios", "Catálogo de Municipios del Estado de Puebla", "Listado oficial de los 217 municipios de Puebla con clave geoestadística (CVEGEO) y slug.", "/api/v1/municipios", "municipios"},
		{"microrregiones", "Catálogo de Microrregiones de Puebla", "Delimitación oficial de microrregiones estatales para planeación regional.", "/api/v1/microrregiones", "regiones"},
		{"macrorregiones", "Catálogo de Macrorregiones de Puebla", "Delimitación oficial de macrorregiones del Estado de Puebla.", "/api/v1/macrorregiones", "regiones"},
		{"dimensiones", "Catálogo de Dimensiones Estadísticas (SEI Puebla)", "Dimensiones temáticas del Sistema Estatal de Información de Puebla.", "", "estadística"},
		{"tematicas", "Catálogo de Temáticas Estadísticas (SEI Puebla)", "Clasificación de temáticas asociadas a las fichas municipales y regionales.", "", "estadística"},
		{"indicadores", "Catálogo Maestro de Indicadores Municipales (SEI Puebla)", "Metadatos, fuentes y métodos de cálculo de los indicadores municipales y regionales.", "/api/v1/indicadores", "indicadores"},
		{"variables", "Catálogo de Variables Estadísticas (SEI Puebla)", "Variables base utilizadas en la construcción de indicadores municipales.", "", "variables"},
	}

	defaultOrg := &ckanOrganization{
		Name:  "CEIGEP Puebla",
		Title: "Comité Estatal de Información Estadística y Geográfica de Puebla (CEIGEP)",
	}

	for _, sc := range staticCatalogs {
		id := "catalogo_" + sc.slug
		pkg := ckanPackage{
			ID:               id,
			Name:             id,
			Title:            sc.title,
			Notes:            sc.desc,
			MetadataModified: latestModified,
			Organization:     defaultOrg,
			Tags: []ckanTag{
				{Name: sc.tag, DisplayName: sc.tag},
				{Name: "puebla", DisplayName: "puebla"},
			},
		}
		if sc.jsonPath != "" {
			if jURL := sanitizeExternalURL(base + sc.jsonPath); jURL != "" {
				pkg.Resources = append(pkg.Resources, ckanResource{
					ID:               buildSafeResourceID(id, "json", usedResIDs),
					Name:             sc.title + " (API JSON)",
					Format:           "JSON",
					URL:              jURL,
					MetadataModified: latestModified,
				})
			}
		}
		if xURL := sanitizeExternalURL(base + "/datos-abiertos/exportar/" + sc.slug); xURL != "" {
			pkg.Resources = append(pkg.Resources, ckanResource{
				ID:               buildSafeResourceID(id, "xlsx", usedResIDs),
				Name:             sc.title + " (XLSX)",
				Format:           "XLSX",
				URL:              xURL,
				MetadataModified: latestModified,
			})
		}
		pkgs = append(pkgs, pkg)
	}

	// 2. Individual municipal/regional statistical indicators.
	aliases := make(map[string]string, len(indicadores))
	seenIDs := make(map[string]struct{}, len(pkgs)+len(indicadores))
	for _, p := range pkgs {
		seenIDs[p.ID] = struct{}{}
	}

	for _, ind := range indicadores {
		if ind.ID <= 0 {
			continue
		}
		numStr := strconv.Itoa(ind.ID)
		id := fmt.Sprintf("indicador_%d", ind.ID)
		if tech := makeSafeIdentifier(ind.NombreTecnico, 140); tech != "" {
			id = fmt.Sprintf("indicador_%d_%s", ind.ID, tech)
		}
		if _, dup := seenIDs[strings.ToLower(id)]; dup {
			continue
		}
		seenIDs[strings.ToLower(id)] = struct{}{}
		aliases[numStr] = id
		aliases["indicador_"+numStr] = id

		org := defaultOrg
		var tags []ckanTag
		if tem, ok := temByID[ind.TematicaID]; ok {
			if strings.TrimSpace(tem.Nombre) != "" {
				tags = append(tags, ckanTag{Name: tem.Nombre, DisplayName: tem.Nombre})
			}
			if dim, ok := dimByID[tem.DimensionID]; ok && strings.TrimSpace(dim.Nombre) != "" {
				org = &ckanOrganization{
					Name:  firstNonEmpty(dim.NombreTecnico, dim.Nombre),
					Title: dim.Nombre,
				}
			}
		}
		if strings.TrimSpace(ind.TipoDato) != "" {
			tags = append(tags, ckanTag{Name: ind.TipoDato, DisplayName: ind.TipoDato})
		}

		var notes strings.Builder
		if d := strings.TrimSpace(ind.Descripcion); d != "" {
			notes.WriteString(d)
		}
		if f := strings.TrimSpace(ind.Fuente); f != "" {
			if notes.Len() > 0 {
				notes.WriteString(" ")
			}
			fmt.Fprintf(&notes, "Fuente: %s.", f)
		}
		if m := strings.TrimSpace(ind.MetodoCalculo); m != "" {
			if notes.Len() > 0 {
				notes.WriteString(" ")
			}
			fmt.Fprintf(&notes, "Método de cálculo: %s", m)
		}

		mod := firstNonEmpty(ind.UpdatedAt, ind.CreatedAt, latestModified)
		title := firstNonEmpty(strings.TrimSpace(ind.NombreAmigable), strings.TrimSpace(ind.NombreTecnico), id)
		pkg := ckanPackage{
			ID:               id,
			Name:             id,
			Title:            title,
			Notes:            notes.String(),
			MetadataCreated:  ind.CreatedAt,
			MetadataModified: mod,
			Organization:     org,
			Tags:             tags,
		}

		if xURL := sanitizeExternalURL(base + "/datos-abiertos/exportar/indicadores"); xURL != "" {
			pkg.Resources = append(pkg.Resources, ckanResource{
				ID:               buildSafeResourceID("indicador_"+numStr, "xlsx", usedResIDs),
				Name:             "Catálogo de indicadores SEI (XLSX)",
				Format:           "XLSX",
				Description:      "Exportación tabular oficial de indicadores municipales.",
				URL:              xURL,
				MetadataModified: mod,
			})
		}
		if jURL := sanitizeExternalURL(base + "/api/v1/indicadores/" + numStr); jURL != "" {
			pkg.Resources = append(pkg.Resources, ckanResource{
				ID:               buildSafeResourceID("indicador_"+numStr, "json", usedResIDs),
				Name:             title + " (Metadatos JSON)",
				Format:           "JSON",
				URL:              jURL,
				MetadataModified: mod,
			})
		}
		pkgs = append(pkgs, pkg)
	}

	return a.store.put(portal.BaseURL, ttl, pkgs, aliases), nil
}

func (a *pueblaSEIAdapter) Search(ctx context.Context, portal CKANPortal, params searchParams) (int, []DatasetSummary, *SearchFacets, error) {
	cat, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return 0, nil, nil, err
	}
	total, summaries, facets := searchIndexedPackages(a.p, portal, cat.pkgs, params)
	return total, summaries, facets, nil
}

func (a *pueblaSEIAdapter) GetDataset(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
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

func (a *pueblaSEIAdapter) GetResource(ctx context.Context, portal CKANPortal, resID string) (ckanResource, bool, error) {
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

func (a *pueblaSEIAdapter) QueryDatastore(_ context.Context, _ CKANPortal, _ ckanResource, _ datastoreQuery) (datastorePage, bool, error) {
	return datastorePage{}, false, nil
}

func (a *pueblaSEIAdapter) ListOrganizations(ctx context.Context, portal CKANPortal) ([]OrganizationSummary, error) {
	cat, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return nil, err
	}
	return aggregatePackageOrganizations(portal, cat.pkgs), nil
}

// --- SPED Puebla (Sistema de Seguimiento a la Planeación y Evaluación del Desarrollo) ---

type spedListResponse struct {
	Success     bool            `json:"success"`
	Total       flexInt         `json:"total"`
	PerPage     flexInt         `json:"per_page"`
	CurrentPage int             `json:"current_page"`
	LastPage    int             `json:"last_page"`
	Data        []spedIndicador `json:"data"`
}

type spedDetailResponse struct {
	Success bool           `json:"success"`
	Data    *spedIndicador `json:"data"`
}

type spedIndicador struct {
	ID               int             `json:"id"`
	Nombre           string          `json:"nombre"`
	Slug             string          `json:"slug"`
	Descripcion      string          `json:"descripcion"`
	ProgramaDerivado string          `json:"programa_derivado"`
	Programa         string          `json:"programa"`
	Tematica         string          `json:"tematica"`
	LineaBase        string          `json:"linea_base"`
	DatoLineaBase    string          `json:"dato_linea_base"`
	MetaAnio         flexInt         `json:"meta_anio"`
	Meta             string          `json:"meta"`
	UnidadMedida     string          `json:"unidad_medida"`
	Fuente           string          `json:"fuente"`
	Periodicidad     string          `json:"periodicidad"`
	Cobertura        string          `json:"cobertura"`
	Tendencia        string          `json:"tendencia"`
	Formula          string          `json:"formula"`
	FechaActualiza   string          `json:"fecha_actualizacion"`
	AnioUltimoDato   flexInt         `json:"anio_ultimo_dato_validado"`
	UltimoDato       string          `json:"ultimo_dato_validado"`
	Institucion      *spedInstituc   `json:"institucion"`
	DatosAnuales     []spedDatoAnual `json:"datos_anuales"`
}

type spedInstituc struct {
	ID     int    `json:"id"`
	Nombre string `json:"nombre"`
}

type spedDatoAnual struct {
	ID                 int     `json:"id"`
	Anio               flexInt `json:"anio"`
	ValorDato          string  `json:"valor_dato"`
	Resultados         string  `json:"resultados"`
	Observaciones      string  `json:"observaciones"`
	FechaActualizacion string  `json:"fecha_actualizacion"`
}

type pueblaSPEDAdapter struct {
	p     *DataMXProvider
	store indexedCatalogStore
}

func newPueblaSPEDAdapter(p *DataMXProvider) *pueblaSPEDAdapter {
	return &pueblaSPEDAdapter{
		p:     p,
		store: newIndexedCatalogStore(),
	}
}

func (a *pueblaSPEDAdapter) Platform() string { return PlatformPueblaSPED }

func parseSPEDResourceNumericID(resID string) (int, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(resID))
	if !strings.HasPrefix(trimmed, "sped_") || !strings.HasSuffix(trimmed, "_serie") {
		return 0, false
	}
	mid := strings.TrimSuffix(strings.TrimPrefix(trimmed, "sped_"), "_serie")
	n, err := strconv.Atoi(mid)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func (a *pueblaSPEDAdapter) loadCatalog(ctx context.Context, portal CKANPortal) (indexedPortalCatalog, error) {
	ttl := a.p.httpClient.CacheTTL()
	if cat, ok := a.store.get(ctx, portal.BaseURL, ttl); ok {
		return cat, nil
	}

	base := strings.TrimRight(portal.BaseURL, "/")
	var all []spedIndicador
	for page := 1; page <= spedMaxPages; page++ {
		endpoint := fmt.Sprintf("%s/api/v1/indicadores?per_page=%d&page=%d", base, spedPageSize, page)
		var resp spedListResponse
		if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success }); err != nil {
			return indexedPortalCatalog{}, err
		}
		if !resp.Success {
			return indexedPortalCatalog{}, &portalAPIError{portal: portal.ID, message: "respuesta no exitosa en /api/v1/indicadores"}
		}
		all = append(all, resp.Data...)
		if resp.LastPage <= page || len(resp.Data) == 0 {
			break
		}
	}

	pkgs := make([]ckanPackage, 0, len(all))
	aliases := make(map[string]string, len(all))
	seenIDs := make(map[string]struct{}, len(all))

	for _, ind := range all {
		if ind.ID <= 0 {
			continue
		}
		numStr := strconv.Itoa(ind.ID)
		id := makeSafeIdentifier(ind.Slug, maxDatasetIDRunes)
		if id == "" || !datasetIDRx.MatchString(id) {
			id = "indicador_" + numStr
		}
		if _, dup := seenIDs[strings.ToLower(id)]; dup {
			id = makeSafeIdentifier(fmt.Sprintf("%s_%d", id, ind.ID), maxDatasetIDRunes)
		}
		seenIDs[strings.ToLower(id)] = struct{}{}
		aliases[numStr] = id
		aliases["indicador_"+numStr] = id

		orgName := "Gobierno del Estado de Puebla (SPED)"
		if ind.Institucion != nil && strings.TrimSpace(ind.Institucion.Nombre) != "" {
			orgName = strings.TrimSpace(ind.Institucion.Nombre)
		}

		var notes strings.Builder
		if d := strings.TrimSpace(ind.Descripcion); d != "" {
			notes.WriteString(d)
		}
		var metaParts []string
		if ind.UnidadMedida != "" {
			metaParts = append(metaParts, "Unidad: "+strings.TrimSpace(ind.UnidadMedida))
		}
		if ind.Periodicidad != "" {
			metaParts = append(metaParts, "Periodicidad: "+strings.TrimSpace(ind.Periodicidad))
		}
		if ind.DatoLineaBase != "" {
			metaParts = append(metaParts, fmt.Sprintf("Línea base (%s): %s", firstNonEmpty(ind.LineaBase, "base"), ind.DatoLineaBase))
		}
		if ind.Meta != "" {
			metaParts = append(metaParts, fmt.Sprintf("Meta %d: %s", int(ind.MetaAnio), ind.Meta))
		}
		if ind.UltimoDato != "" {
			metaParts = append(metaParts, fmt.Sprintf("Último dato validado (%d): %s", int(ind.AnioUltimoDato), ind.UltimoDato))
		}
		if ind.Fuente != "" {
			metaParts = append(metaParts, "Fuente: "+strings.TrimSpace(ind.Fuente))
		}
		if len(metaParts) > 0 {
			if notes.Len() > 0 {
				notes.WriteString(" — ")
			}
			notes.WriteString(strings.Join(metaParts, " | "))
		}

		mod := strings.TrimSpace(ind.FechaActualiza)
		if mod == "" && ind.AnioUltimoDato > 0 {
			mod = fmt.Sprintf("%04d-01-01", int(ind.AnioUltimoDato))
		}

		var tags []ckanTag
		seenTags := make(map[string]struct{}, 4)
		for _, t := range []string{ind.Tematica, ind.Programa, ind.Periodicidad, ind.Cobertura} {
			cleaned := strings.TrimSpace(t)
			if cleaned == "" {
				continue
			}
			tk := strings.ToLower(cleaned)
			if _, dup := seenTags[tk]; dup {
				continue
			}
			seenTags[tk] = struct{}{}
			tags = append(tags, ckanTag{Name: cleaned, DisplayName: cleaned})
		}

		detailURL := sanitizeExternalURL(base + "/api/v1/indicadores/" + numStr)
		resID := "sped_" + numStr + "_serie"

		pkg := ckanPackage{
			ID:               id,
			Name:             id,
			Title:            firstNonEmpty(strings.TrimSpace(ind.Nombre), id),
			Notes:            notes.String(),
			MetadataModified: mod,
			Organization: &ckanOrganization{
				Name:  orgName,
				Title: orgName,
			},
			Tags: tags,
			Resources: []ckanResource{
				{
					ID:               resID,
					Name:             "Serie histórica anual del indicador",
					Format:           "JSON",
					Description:      "Registros anuales validados (año, valor, unidad, meta, resultados y observaciones).",
					URL:              detailURL,
					DatastoreActive:  true,
					MetadataModified: mod,
				},
			},
		}
		pkgs = append(pkgs, pkg)
	}

	return a.store.put(portal.BaseURL, ttl, pkgs, aliases), nil
}

func (a *pueblaSPEDAdapter) Search(ctx context.Context, portal CKANPortal, params searchParams) (int, []DatasetSummary, *SearchFacets, error) {
	cat, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return 0, nil, nil, err
	}
	total, summaries, facets := searchIndexedPackages(a.p, portal, cat.pkgs, params)
	return total, summaries, facets, nil
}

func (a *pueblaSPEDAdapter) GetDataset(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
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

func (a *pueblaSPEDAdapter) GetResource(ctx context.Context, portal CKANPortal, resID string) (ckanResource, bool, error) {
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

func (a *pueblaSPEDAdapter) QueryDatastore(ctx context.Context, portal CKANPortal, res ckanResource, q datastoreQuery) (datastorePage, bool, error) {
	indID, ok := parseSPEDResourceNumericID(res.ID)
	if !ok {
		return datastorePage{}, false, nil
	}
	endpoint := fmt.Sprintf("%s/api/v1/indicadores/%d", strings.TrimRight(portal.BaseURL, "/"), indID)
	var resp spedDetailResponse
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success && resp.Data != nil }); err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return datastorePage{}, false, nil
		}
		return datastorePage{}, true, err
	}
	if !resp.Success || resp.Data == nil {
		return datastorePage{}, false, nil
	}

	ind := resp.Data
	allCols := []string{"anio", "valor_dato", "unidad_medida", "meta", "periodicidad", "fecha_actualizacion", "resultados", "observaciones"}
	records := make([]map[string]any, 0, max(1, len(ind.DatosAnuales)))
	for _, da := range ind.DatosAnuales {
		rec := map[string]any{
			"anio":                strconv.Itoa(int(da.Anio)),
			"valor_dato":          da.ValorDato,
			"unidad_medida":       ind.UnidadMedida,
			"meta":                ind.Meta,
			"periodicidad":        ind.Periodicidad,
			"fecha_actualizacion": da.FechaActualizacion,
			"resultados":          da.Resultados,
			"observaciones":       da.Observaciones,
		}
		records = append(records, rec)
	}
	if len(records) == 0 && ind.UltimoDato != "" {
		records = append(records, map[string]any{
			"anio":                strconv.Itoa(int(ind.AnioUltimoDato)),
			"valor_dato":          ind.UltimoDato,
			"unidad_medida":       ind.UnidadMedida,
			"meta":                ind.Meta,
			"periodicidad":        ind.Periodicidad,
			"fecha_actualizacion": ind.FechaActualiza,
			"resultados":          "",
			"observaciones":       "",
		})
	}

	filtered := filterInMemoryRecords(records, allCols, q.Filters, q.Query)
	if q.SortExpr != "" {
		sortInMemoryRecords(filtered, q.SortExpr)
	}

	cols := allCols
	if len(q.Fields) > 0 {
		if subset := filterRequestedColumns(allCols, q.Fields); len(subset) > 0 {
			cols = subset
		}
	}
	if q.Distinct {
		filtered = deduplicateInMemoryRecords(filtered, cols)
	}

	total := len(filtered)
	var pageRecords []map[string]any
	if q.Offset < total {
		end := min(q.Offset+q.Limit, total)
		pageRecords = filtered[q.Offset:end]
	}

	return datastorePage{
		RawColumns: cols,
		Records:    pageRecords,
		Total:      total,
	}, true, nil
}

func filterInMemoryRecords(records []map[string]any, cols []string, filters map[string]string, query string) []map[string]any {
	if len(filters) == 0 && strings.TrimSpace(query) == "" {
		return slices.Clone(records)
	}
	colByFold := make(map[string]string, len(cols))
	for _, c := range cols {
		colByFold[foldSearchText(c)] = c
	}
	qFold := foldSearchText(query)
	out := make([]map[string]any, 0, len(records))
	for _, rec := range records {
		matched := true
		for fk, fv := range filters {
			actualCol, exists := colByFold[foldSearchText(fk)]
			if !exists {
				matched = false
				break
			}
			if foldSearchText(stringifyValue(rec[actualCol])) != foldSearchText(fv) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		if qFold != "" {
			foundText := false
			for _, c := range cols {
				if strings.Contains(foldSearchText(stringifyValue(rec[c])), qFold) {
					foundText = true
					break
				}
			}
			if !foundText {
				continue
			}
		}
		out = append(out, rec)
	}
	return out
}

func sortInMemoryRecords(records []map[string]any, sortExpr string) {
	first := strings.TrimSpace(strings.Split(sortExpr, ",")[0])
	toks := strings.Fields(first)
	if len(toks) == 0 {
		return
	}
	targetFold := foldSearchText(toks[0])
	desc := len(toks) >= 2 && strings.EqualFold(toks[1], "desc")

	var colKey string
	if len(records) > 0 {
		for k := range records[0] {
			if foldSearchText(k) == targetFold {
				colKey = k
				break
			}
		}
	}
	if colKey == "" {
		return
	}

	slices.SortStableFunc(records, func(a, b map[string]any) int {
		sa := strings.TrimSpace(stringifyValue(a[colKey]))
		sb := strings.TrimSpace(stringifyValue(b[colKey]))
		na, errA := strconv.ParseFloat(sa, 64)
		nb, errB := strconv.ParseFloat(sb, 64)
		var c int
		if errA == nil && errB == nil {
			c = cmp.Compare(na, nb)
		} else {
			c = strings.Compare(foldSearchText(sa), foldSearchText(sb))
		}
		if desc {
			return -c
		}
		return c
	})
}

func deduplicateInMemoryRecords(records []map[string]any, cols []string) []map[string]any {
	seen := make(map[string]struct{}, len(records))
	out := make([]map[string]any, 0, len(records))
	for _, rec := range records {
		var b strings.Builder
		for i, c := range cols {
			if i > 0 {
				b.WriteByte('\x1f')
			}
			b.WriteString(stringifyValue(rec[c]))
		}
		key := b.String()
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, rec)
	}
	return out
}

func (a *pueblaSPEDAdapter) ListOrganizations(ctx context.Context, portal CKANPortal) ([]OrganizationSummary, error) {
	cat, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return nil, err
	}
	return aggregatePackageOrganizations(portal, cat.pkgs), nil
}
