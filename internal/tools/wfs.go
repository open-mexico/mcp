package tools

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/open-mexico/mcp-mexico/internal/client"
)

var wfsWorkspaceTitles = map[string]string{
	"agua":                     "Agua y Recursos Hídricos",
	"contexto":                 "Contexto Territorial y Geográfico",
	"cultura":                  "Cultura",
	"educacion":                "Educación",
	"energia":                  "Energía y Transición Energética",
	"humanidades_ciencias":     "Humanidades, Ciencias y Tecnologías",
	"salud":                    "Salud",
	"seguridad_humana":         "Seguridad Humana",
	"sistemas_socioecologicos": "Sistemas Socioecológicos y Biodiversidad",
	"sob_alim":                 "Soberanía Alimentaria",
	"toxicidad":                "Toxicidad y Contaminación Ambiental",
	"vivienda":                 "Vivienda y Hábitat",
}

type wfsParsedFeatureType struct {
	Name     string
	Title    string
	Abstract string
	Keywords []string
	SRS      string
}

type wfsAdapter struct {
	p     *DataMXProvider
	store indexedCatalogStore
}

func newWFSAdapter(p *DataMXProvider) *wfsAdapter {
	return &wfsAdapter{
		p:     p,
		store: newIndexedCatalogStore(),
	}
}

func (a *wfsAdapter) Platform() string { return PlatformOGCWFS }

func parseWFSCapabilitiesXML(raw []byte) ([]wfsParsedFeatureType, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var (
		hasCapabilitiesRoot bool
		features            []wfsParsedFeatureType
		cur                 *wfsParsedFeatureType
		inKeywordsBlock     bool
		charBuf             strings.Builder
	)

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: parse wfs capabilities xml: %v", client.ErrInvalidJSON, err)
		}

		switch t := tok.(type) {
		case xml.StartElement:
			local := strings.ToLower(t.Name.Local)
			if strings.Contains(local, "capabilities") {
				hasCapabilitiesRoot = true
			}
			if local == "featuretype" && cur == nil {
				cur = &wfsParsedFeatureType{}
				charBuf.Reset()
				continue
			}
			if cur != nil {
				if local == "keywords" {
					inKeywordsBlock = true
				}
				charBuf.Reset()
			}

		case xml.CharData:
			if cur != nil {
				charBuf.Write(t)
			}

		case xml.EndElement:
			local := strings.ToLower(t.Name.Local)
			if cur == nil {
				continue
			}
			text := strings.TrimSpace(charBuf.String())
			switch local {
			case "featuretype":
				if strings.TrimSpace(cur.Name) != "" {
					features = append(features, *cur)
				}
				cur = nil
				inKeywordsBlock = false
			case "name":
				if cur.Name == "" {
					cur.Name = text
				}
			case "title":
				if cur.Title == "" {
					cur.Title = text
				}
			case "abstract":
				if cur.Abstract == "" {
					cur.Abstract = text
				}
			case "srs", "defaultsrs", "defaultcrs":
				if cur.SRS == "" {
					cur.SRS = text
				}
			case "keyword":
				if text != "" {
					cur.Keywords = append(cur.Keywords, text)
				}
			case "keywords":
				if text != "" {
					for _, part := range strings.Split(text, ",") {
						kw := strings.TrimSpace(part)
						if kw != "" {
							cur.Keywords = append(cur.Keywords, kw)
						}
					}
				}
				inKeywordsBlock = false
			default:
				if inKeywordsBlock && text != "" {
					cur.Keywords = append(cur.Keywords, text)
				}
			}
			charBuf.Reset()
		}
	}

	if !hasCapabilitiesRoot {
		return nil, fmt.Errorf("%w: missing WFS_Capabilities root element", client.ErrInvalidJSON)
	}
	return features, nil
}

func humanizeWFSIdentifier(raw string) string {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return ""
	}
	if mapped, ok := wfsWorkspaceTitles[strings.ToLower(cleaned)]; ok {
		return mapped
	}
	replaced := strings.NewReplacer("_", " ", "-", " ").Replace(cleaned)
	words := strings.Fields(replaced)
	for i, w := range words {
		runes := []rune(w)
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
			words[i] = string(runes)
		}
	}
	return strings.Join(words, " ")
}

func (a *wfsAdapter) loadCatalog(ctx context.Context, portal CKANPortal) (indexedPortalCatalog, error) {
	ttl := a.p.httpClient.CacheTTL()
	if cat, ok := a.store.get(ctx, portal.BaseURL, ttl); ok {
		return cat, nil
	}

	endpoint := strings.TrimRight(portal.BaseURL, "/") + defaultWFSHealthPath
	var parsed []wfsParsedFeatureType
	_, _, err := a.p.httpClient.GetBytesConditional(ctx, endpoint, func(b []byte) error {
		fts, parseErr := parseWFSCapabilitiesXML(b)
		if parseErr != nil {
			return parseErr
		}
		parsed = fts
		return nil
	})
	if err != nil {
		return indexedPortalCatalog{}, err
	}

	pkgs := make([]ckanPackage, 0, len(parsed))
	seenDatasetIDs := make(map[string]struct{}, len(parsed))
	usedResourceIDs := make(map[string]struct{}, len(parsed)*3)
	bareCounts := make(map[string]int, len(parsed))
	bareTargets := make(map[string]string, len(parsed))

	for idx, ft := range parsed {
		typeName := strings.TrimSpace(ft.Name)
		if typeName == "" {
			continue
		}
		workspace := ""
		bareLayer := typeName
		if colon := strings.IndexByte(typeName, ':'); colon > 0 && colon+1 < len(typeName) {
			workspace = strings.TrimSpace(typeName[:colon])
			bareLayer = strings.TrimSpace(typeName[colon+1:])
		}

		rawSlug := strings.ReplaceAll(typeName, ":", "__")
		id := makeSafeIdentifier(rawSlug, maxDatasetIDRunes)
		if id == "" || !datasetIDRx.MatchString(id) {
			id = fmt.Sprintf("wfs_layer_%d", idx+1)
		}
		baseID := id
		for n := 2; ; n++ {
			k := strings.ToLower(id)
			if _, dup := seenDatasetIDs[k]; !dup {
				seenDatasetIDs[k] = struct{}{}
				break
			}
			id = makeSafeIdentifier(fmt.Sprintf("%s_%d", baseID, n), maxDatasetIDRunes)
		}

		if safeBare := makeSafeIdentifier(bareLayer, maxDatasetIDRunes); safeBare != "" {
			bk := strings.ToLower(safeBare)
			bareCounts[bk]++
			bareTargets[bk] = id
		}

		title := strings.TrimSpace(ft.Title)
		if title == "" || strings.EqualFold(title, bareLayer) || strings.EqualFold(title, typeName) {
			title = humanizeWFSIdentifier(bareLayer)
		}
		notes := strings.TrimSpace(ft.Abstract)
		if notes == "" {
			if workspace != "" {
				notes = fmt.Sprintf("Capa geoespacial OGC WFS %s del eje temático %s (%s).", typeName, humanizeWFSIdentifier(workspace), firstNonEmpty(ft.SRS, "EPSG:4326"))
			} else {
				notes = fmt.Sprintf("Capa geoespacial OGC WFS %s (%s).", typeName, firstNonEmpty(ft.SRS, "EPSG:4326"))
			}
		}

		pkg := ckanPackage{
			ID:    id,
			Name:  id,
			Title: firstNonEmpty(title, id),
			Notes: notes,
		}

		if workspace != "" {
			pkg.Organization = &ckanOrganization{
				Name:  workspace,
				Title: humanizeWFSIdentifier(workspace),
			}
		}

		seenTags := make(map[string]struct{}, len(ft.Keywords)+2)
		addTag := func(rawTag string) {
			t := strings.TrimSpace(rawTag)
			if t == "" || strings.EqualFold(t, "features") {
				return
			}
			k := strings.ToLower(t)
			if _, dup := seenTags[k]; dup {
				return
			}
			seenTags[k] = struct{}{}
			pkg.Tags = append(pkg.Tags, ckanTag{Name: t, DisplayName: t})
		}
		if workspace != "" {
			addTag(workspace)
		}
		for _, kw := range ft.Keywords {
			addTag(kw)
		}

		if csvURL := buildGeoNodeWFSURL(portal.BaseURL, typeName, "csv"); csvURL != "" {
			pkg.Resources = append(pkg.Resources, ckanResource{
				ID:          buildSafeResourceID(id, "csv", usedResourceIDs),
				Name:        pkg.Title + " (WFS CSV)",
				Format:      "CSV",
				Description: "Tabla de atributos exportada vía OGC WFS GetFeature en formato CSV (máx. 1000 registros).",
				URL:         csvURL,
			})
		}
		if gjURL := buildGeoNodeWFSURL(portal.BaseURL, typeName, "application/json"); gjURL != "" {
			pkg.Resources = append(pkg.Resources, ckanResource{
				ID:          buildSafeResourceID(id, "geojson", usedResourceIDs),
				Name:        pkg.Title + " (WFS GeoJSON)",
				Format:      "GEOJSON",
				Description: "Capa vectorial exportada vía OGC WFS GetFeature en formato GeoJSON (máx. 1000 registros).",
				URL:         gjURL,
			})
		}
		if capURL := sanitizeExternalURL(strings.TrimRight(portal.BaseURL, "/") + defaultWFSHealthPath); capURL != "" {
			pkg.Resources = append(pkg.Resources, ckanResource{
				ID:          buildSafeResourceID(id, "wfs", usedResourceIDs),
				Name:        "Servicio OGC WFS (" + typeName + ")",
				Format:      "WFS",
				Description: " Capacidades del servicio OGC Web Feature Service.",
				URL:         capURL,
			})
		}

		pkgs = append(pkgs, pkg)
	}

	aliases := make(map[string]string)
	for bk, count := range bareCounts {
		if count == 1 {
			aliases[bk] = bareTargets[bk]
		}
	}

	return a.store.put(portal.BaseURL, ttl, pkgs, aliases), nil
}

func (a *wfsAdapter) Search(ctx context.Context, portal CKANPortal, params searchParams) (int, []DatasetSummary, *SearchFacets, error) {
	cat, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return 0, nil, nil, err
	}
	total, summaries, facets := searchIndexedPackages(a.p, portal, cat.pkgs, params)
	return total, summaries, facets, nil
}

func (a *wfsAdapter) GetDataset(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
	cat, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return ckanPackage{}, false, err
	}
	key := strings.ToLower(strings.TrimSpace(id))
	pkg, ok := cat.byID[key]
	if !ok {
		return ckanPackage{}, true, nil
	}
	return pkg, false, nil
}

func (a *wfsAdapter) GetResource(ctx context.Context, portal CKANPortal, resID string) (ckanResource, bool, error) {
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

func (a *wfsAdapter) QueryDatastore(_ context.Context, _ CKANPortal, _ ckanResource, _ datastoreQuery) (datastorePage, bool, error) {
	return datastorePage{}, false, nil
}

func (a *wfsAdapter) ListOrganizations(ctx context.Context, portal CKANPortal) ([]OrganizationSummary, error) {
	cat, err := a.loadCatalog(ctx, portal)
	if err != nil {
		return nil, err
	}
	return aggregatePackageOrganizations(portal, cat.pkgs), nil
}
