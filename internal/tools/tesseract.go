package tools

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

const (
	tesseractDefaultRowLimit = "1000"
	maxTesseractDimResources = 3
)

type tesseractCubesResponse struct {
	Name  string          `json:"name"`
	Cubes []tesseractCube `json:"cubes"`
}

type tesseractCube struct {
	Name         string               `json:"name"`
	MinAuthLevel int                  `json:"min_auth_level"`
	Annotations  map[string]string    `json:"annotations"`
	Dimensions   []tesseractDimension `json:"dimensions"`
	Measures     []tesseractMeasure   `json:"measures"`
}

type tesseractDimension struct {
	Name        string               `json:"name"`
	Type        string               `json:"type"`
	Annotations map[string]string    `json:"annotations"`
	Hierarchies []tesseractHierarchy `json:"hierarchies"`
}

type tesseractHierarchy struct {
	Name        string            `json:"name"`
	Annotations map[string]string `json:"annotations"`
	Levels      []tesseractLevel  `json:"levels"`
}

type tesseractLevel struct {
	Name        string            `json:"name"`
	Annotations map[string]string `json:"annotations"`
}

type tesseractMeasure struct {
	Name        string            `json:"name"`
	Annotations map[string]string `json:"annotations"`
}

type tesseractLevelChoice struct {
	dimName   string
	levelName string
	labelES   string
	isTime    bool
}

type tesseractAdapter struct {
	p     *DataMXProvider
	store indexedCatalogStore
}

func newTesseractAdapter(p *DataMXProvider) *tesseractAdapter {
	return &tesseractAdapter{
		p:     p,
		store: newIndexedCatalogStore(),
	}
}

func (a *tesseractAdapter) Platform() string { return PlatformTesseract }

func extractTesseractLevels(cube tesseractCube) []tesseractLevelChoice {
	out := make([]tesseractLevelChoice, 0, len(cube.Dimensions))
	seen := make(map[string]struct{}, len(cube.Dimensions))
	for _, dim := range cube.Dimensions {
		if len(dim.Hierarchies) == 0 || len(dim.Hierarchies[0].Levels) == 0 {
			continue
		}
		h := dim.Hierarchies[0]
		// Prefer the coarsest/top-level drilldown (or Year/State level) to keep default queries fast and compact.
		chosen := h.Levels[0]
		for _, lvl := range h.Levels {
			ln := strings.ToLower(strings.TrimSpace(lvl.Name))
			if ln == "year" || ln == "state" || ln == "country" {
				chosen = lvl
				break
			}
		}
		lvlName := strings.TrimSpace(chosen.Name)
		if lvlName == "" {
			continue
		}
		k := strings.ToLower(lvlName)
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		label := firstNonEmpty(
			chosen.Annotations["caption_es"],
			h.Annotations["caption_es"],
			dim.Annotations["caption_es"],
			lvlName,
		)
		isTime := strings.EqualFold(dim.Type, "time") ||
			strings.Contains(strings.ToLower(lvlName), "year") ||
			strings.Contains(strings.ToLower(lvlName), "quarter") ||
			strings.Contains(strings.ToLower(lvlName), "month")
		out = append(out, tesseractLevelChoice{
			dimName:   dim.Name,
			levelName: lvlName,
			labelES:   label,
			isTime:    isTime,
		})
	}
	return out
}

func buildTesseractDataURL(baseURL, ext, cubeName string, drilldowns, measures []string) string {
	cleanedBase := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if cleanedBase == "" || cubeName == "" || len(drilldowns) == 0 || len(measures) == 0 {
		return ""
	}
	q := url.Values{}
	q.Set("cube", cubeName)
	q.Set("drilldowns", strings.Join(drilldowns, ","))
	q.Set("measures", strings.Join(measures, ","))
	q.Set("limit", tesseractDefaultRowLimit)
	return sanitizeExternalURL(fmt.Sprintf("%s/data.%s?%s", cleanedBase, ext, q.Encode()))
}

func (a *tesseractAdapter) loadCatalog(ctx context.Context, portal CKANPortal) (indexedPortalCatalog, error) {
	ttl := a.p.httpClient.CacheTTL()
	if cat, ok := a.store.get(ctx, portal.BaseURL, ttl); ok {
		return cat, nil
	}

	endpoint := strings.TrimRight(portal.BaseURL, "/") + "/cubes"
	var resp tesseractCubesResponse
	if _, err := a.p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return len(resp.Cubes) > 0 }); err != nil {
		return indexedPortalCatalog{}, err
	}

	pkgs := make([]ckanPackage, 0, len(resp.Cubes))
	seenIDs := make(map[string]struct{}, len(resp.Cubes))
	usedResIDs := make(map[string]struct{}, len(resp.Cubes)*4)

	for _, cube := range resp.Cubes {
		rawName := strings.TrimSpace(cube.Name)
		if rawName == "" || cube.MinAuthLevel > 0 {
			continue
		}
		id := makeSafeIdentifier(rawName, maxDatasetIDRunes)
		if id == "" || !datasetIDRx.MatchString(id) {
			continue
		}
		k := strings.ToLower(id)
		if _, dup := seenIDs[k]; dup {
			continue
		}
		seenIDs[k] = struct{}{}

		title := firstNonEmpty(
			strings.TrimSpace(cube.Annotations["table_es"]),
			strings.TrimSpace(cube.Annotations["caption_es"]),
			strings.TrimSpace(cube.Annotations["table_en"]),
			rawName,
		)
		sourceName := firstNonEmpty(
			strings.TrimSpace(cube.Annotations["source_name"]),
			"Secretaría de Economía (Data México)",
		)
		topicES := strings.TrimSpace(cube.Annotations["topic_es"])
		subtopic := strings.TrimSpace(cube.Annotations["subtopic"])
		if strings.EqualFold(subtopic, "hidden") {
			subtopic = ""
		}

		levels := extractTesseractLevels(cube)
		measureNames := make([]string, 0, len(cube.Measures))
		measureLabels := make([]string, 0, len(cube.Measures))
		for _, m := range cube.Measures {
			mn := strings.TrimSpace(m.Name)
			if mn == "" {
				continue
			}
			measureNames = append(measureNames, mn)
			measureLabels = append(measureLabels, firstNonEmpty(strings.TrimSpace(m.Annotations["caption_es"]), mn))
		}

		dimLabels := make([]string, 0, len(levels))
		for _, l := range levels {
			dimLabels = append(dimLabels, l.labelES)
		}

		var notesBuilder strings.Builder
		if desc := strings.TrimSpace(firstNonEmpty(cube.Annotations["source_description"], cube.Annotations["description_es"], cube.Annotations["table_en"])); desc != "" && !strings.EqualFold(desc, title) {
			notesBuilder.WriteString(desc)
			notesBuilder.WriteString(". ")
		}
		fmt.Fprintf(&notesBuilder, "Cubo estadístico OLAP de Data México (%s) publicado con fuente %s.", rawName, sourceName)
		if len(dimLabels) > 0 {
			fmt.Fprintf(&notesBuilder, " Dimensiones: %s.", strings.Join(dimLabels, ", "))
		}
		if len(measureLabels) > 0 {
			fmt.Fprintf(&notesBuilder, " Medidas: %s.", strings.Join(measureLabels, ", "))
		}

		pkg := ckanPackage{
			ID:    id,
			Name:  id,
			Title: title,
			Notes: notesBuilder.String(),
			Organization: &ckanOrganization{
				Name:  sourceName,
				Title: sourceName,
			},
		}

		seenTags := make(map[string]struct{}, 4)
		for _, tag := range []string{topicES, subtopic, strings.TrimSpace(cube.Annotations["topic_en"])} {
			if tag == "" || strings.EqualFold(tag, "hidden") {
				continue
			}
			tk := strings.ToLower(tag)
			if _, dup := seenTags[tk]; dup {
				continue
			}
			seenTags[tk] = struct{}{}
			pkg.Tags = append(pkg.Tags, ckanTag{Name: tag, DisplayName: tag})
		}

		if len(levels) > 0 && len(measureNames) > 0 {
			primaryDrills := make([]string, 0, 2)
			primaryLabels := make([]string, 0, 2)
			for _, l := range levels {
				if l.isTime {
					primaryDrills = append(primaryDrills, l.levelName)
					primaryLabels = append(primaryLabels, l.labelES)
					break
				}
			}
			for _, l := range levels {
				if len(primaryDrills) >= 2 {
					break
				}
				if len(primaryDrills) == 1 && primaryDrills[0] == l.levelName {
					continue
				}
				primaryDrills = append(primaryDrills, l.levelName)
				primaryLabels = append(primaryLabels, l.labelES)
			}

			summaryLabel := strings.Join(primaryLabels, " × ")
			if csvURL := buildTesseractDataURL(portal.BaseURL, "csv", rawName, primaryDrills, measureNames); csvURL != "" {
				pkg.Resources = append(pkg.Resources, ckanResource{
					ID:          buildSafeResourceID(id, "csv", usedResIDs),
					Name:        fmt.Sprintf("%s (%s — CSV)", title, summaryLabel),
					Format:      "CSV",
					Description: fmt.Sprintf("Serie agregada por %s con medidas: %s.", summaryLabel, strings.Join(measureLabels, ", ")),
					URL:         csvURL,
				})
			}
			if jsonURL := buildTesseractDataURL(portal.BaseURL, "jsonrecords", rawName, primaryDrills, measureNames); jsonURL != "" {
				pkg.Resources = append(pkg.Resources, ckanResource{
					ID:          buildSafeResourceID(id, "json", usedResIDs),
					Name:        fmt.Sprintf("%s (%s — JSON)", title, summaryLabel),
					Format:      "JSON",
					Description: fmt.Sprintf("Registros JSON agregados por %s.", summaryLabel),
					URL:         jsonURL,
				})
			}

			addedDims := 0
			for _, l := range levels {
				if len(primaryDrills) == 1 && primaryDrills[0] == l.levelName {
					continue
				}
				if addedDims >= maxTesseractDimResources {
					break
				}
				dimURL := buildTesseractDataURL(portal.BaseURL, "csv", rawName, []string{l.levelName}, measureNames)
				if dimURL == "" {
					continue
				}
				addedDims++
				dimSuffix := "d" + makeSafeIdentifier(strings.ToLower(l.levelName), 8)
				pkg.Resources = append(pkg.Resources, ckanResource{
					ID:          buildSafeResourceID(id, dimSuffix, usedResIDs),
					Name:        fmt.Sprintf("Desglose por %s (CSV)", l.labelES),
					Format:      "CSV",
					Description: fmt.Sprintf("Totales del cubo %s agrupados por %s.", rawName, l.labelES),
					URL:         dimURL,
				})
			}
		}

		pkgs = append(pkgs, pkg)
	}

	return a.store.put(portal.BaseURL, ttl, pkgs, nil), nil
}

func (a *tesseractAdapter) Search(ctx context.Context, portal CKANPortal, params searchParams) (int, []DatasetSummary, *SearchFacets, error) {
	cat, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return 0, nil, nil, err
	}
	total, summaries, facets := searchIndexedPackages(a.p, portal, cat.pkgs, params)
	return total, summaries, facets, nil
}

func (a *tesseractAdapter) GetDataset(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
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

func (a *tesseractAdapter) GetResource(ctx context.Context, portal CKANPortal, resID string) (ckanResource, bool, error) {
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

func (a *tesseractAdapter) QueryDatastore(_ context.Context, _ CKANPortal, _ ckanResource, _ datastoreQuery) (datastorePage, bool, error) {
	return datastorePage{}, false, nil
}

func (a *tesseractAdapter) ListOrganizations(ctx context.Context, portal CKANPortal) ([]OrganizationSummary, error) {
	cat, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return nil, err
	}
	return aggregatePackageOrganizations(portal, cat.pkgs), nil
}
