package marketplace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	ErrGeographyCatalogUnavailable = errors.New("geography catalog is unavailable for this market")
	ErrGeographyNodeUnavailable = errors.New("geography node is unavailable in this market")
	ErrInvalidGeographyRequest = errors.New("invalid geography request")
)

var geographyNodeCodePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

const (
	GeographyLevelRegion = "region"
	GeographyLevelCity = "city"
	GeographyLevelArea = "area"
	maxGeographyPageLimit = 100
	maxGeographyOffset = 10000
)

type geographyCatalogDocument struct {
	MarketCode string `json:"market_code"`
	CatalogVersion string `json:"catalog_version"`
	DefaultLocale string `json:"default_locale"`
	SupportedLocales []string `json:"supported_locales"`
	Nodes []geographyNodeDocument `json:"nodes"`
}

type geographyNodeDocument struct {
	Code string `json:"code"`
	ParentCode *string `json:"parent_code"`
	Level string `json:"level"`
	Active *bool `json:"active"`
	SortOrder *int `json:"sort_order"`
	Labels map[string]string `json:"labels"`
}

type GeographyCatalog struct {
	MarketCode string
	CatalogVersion string
	DefaultLocale string
	SupportedLocales []string
	nodes map[string]geographyNodeDocument
}

type GeographyNode struct {
	Code string `json:"code"`
	ParentCode *string `json:"parent_code,omitempty"`
	Level string `json:"level"`
	Label string `json:"label"`
	SortOrder int `json:"sort_order"`
}

type GeographyPage struct {
	MarketCode string `json:"market_code"`
	CatalogVersion string `json:"catalog_version"`
	ResolvedLocale string `json:"resolved_locale"`
	Nodes []GeographyNode `json:"nodes"`
	Limit int `json:"limit"`
	Offset int `json:"offset"`
	Total int `json:"total"`
	NextOffset *int `json:"next_offset,omitempty"`
}

func GeographyCatalogDirectory() string {
	if configured := strings.TrimSpace(os.Getenv("GEOGRAPHY_CATALOG_DIR")); configured != "" {
		return configured
	}
	if info, err := os.Stat("config/geography"); err == nil && info.IsDir() {
		return "config/geography"
	}
	if info, err := os.Stat("../../config/geography"); err == nil && info.IsDir() {
		return "../../config/geography"
	}
	return "config/geography"
}

func rejectDuplicateGeographyKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	var readValue func() error
	readValue = func() error {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		delimiter, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		switch delimiter {
		case '{':
			seen := make(map[string]struct{})
			for decoder.More() {
				keyToken, err := decoder.Token()
				if err != nil {
					return err
				}
				key, ok := keyToken.(string)
				if !ok {
					return errors.New("invalid geography object key")
				}
				if _, exists := seen[key]; exists {
					return errors.New("duplicate geography object key")
				}
				seen[key] = struct{}{}
				if err := readValue(); err != nil {
					return err
				}
			}
			end, err := decoder.Token()
			if err != nil || end != json.Delim('}') {
				return errors.New("invalid geography object")
			}
		case '[':
			for decoder.More() {
				if err := readValue(); err != nil {
					return err
				}
			}
			end, err := decoder.Token()
			if err != nil || end != json.Delim(']') {
				return errors.New("invalid geography array")
			}
		default:
			return errors.New("unexpected geography delimiter")
		}
		return nil
	}
	if err := readValue(); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing geography data")
	}
	return nil
}

// LoadGeographyCatalog loads only adopter-managed files. It never calls an
// external provider and rejects incomplete or ambiguous catalog documents.
func LoadGeographyCatalog(directory, marketCode string) (GeographyCatalog, error) {
	marketCode = strings.ToUpper(strings.TrimSpace(marketCode))
	if !marketCodePattern.MatchString(marketCode) {
		return GeographyCatalog{}, ErrGeographyCatalogUnavailable
	}
	data, err := os.ReadFile(filepath.Join(directory, marketCode+".json"))
	if err != nil {
		return GeographyCatalog{}, fmt.Errorf("%w: %s", ErrGeographyCatalogUnavailable, marketCode)
	}
	if err := rejectDuplicateGeographyKeys(data); err != nil {
		return GeographyCatalog{}, fmt.Errorf("%w: invalid catalog document", ErrGeographyCatalogUnavailable)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var document geographyCatalogDocument
	if err := decoder.Decode(&document); err != nil {
		return GeographyCatalog{}, fmt.Errorf("%w: invalid catalog document", ErrGeographyCatalogUnavailable)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return GeographyCatalog{}, fmt.Errorf("%w: trailing catalog data", ErrGeographyCatalogUnavailable)
	}
	if err := validateGeographyCatalogDocument(document, marketCode); err != nil {
		return GeographyCatalog{}, fmt.Errorf("%w: invalid catalog document", ErrGeographyCatalogUnavailable)
	}
	nodes := make(map[string]geographyNodeDocument, len(document.Nodes))
	for _, node := range document.Nodes {
		nodes[node.Code] = node
	}
	locales := append([]string(nil), document.SupportedLocales...)
	sort.Strings(locales)
	return GeographyCatalog{
		MarketCode: marketCode,
		CatalogVersion: document.CatalogVersion,
		DefaultLocale: normalizeMarketLocale(document.DefaultLocale),
		SupportedLocales: locales,
		nodes: nodes,
	}, nil
}

func validateGeographyCatalogDocument(document geographyCatalogDocument, expectedMarket string) error {
	if document.MarketCode != expectedMarket ||
		strings.TrimSpace(document.CatalogVersion) == "" || document.CatalogVersion != strings.TrimSpace(document.CatalogVersion) || len(document.CatalogVersion) > 80 ||
		normalizeMarketLocale(document.DefaultLocale) == "" || normalizeMarketLocale(document.DefaultLocale) != document.DefaultLocale ||
		len(document.SupportedLocales) == 0 || len(document.Nodes) == 0 {
		return ErrInvalidGeographyRequest
	}
	locales := make(map[string]struct{}, len(document.SupportedLocales))
	for _, raw := range document.SupportedLocales {
		locale := normalizeMarketLocale(raw)
		if !marketLocalePattern.MatchString(locale) || locale != raw {
			return ErrInvalidGeographyRequest
		}
		if _, exists := locales[locale]; exists {
			return ErrInvalidGeographyRequest
		}
		locales[locale] = struct{}{}
	}
	if _, ok := locales[normalizeMarketLocale(document.DefaultLocale)]; !ok {
		return ErrInvalidGeographyRequest
	}

	nodes := make(map[string]geographyNodeDocument, len(document.Nodes))
	for _, node := range document.Nodes {
		if !geographyNodeCodePattern.MatchString(node.Code) || node.Active == nil ||
			node.SortOrder == nil || *node.SortOrder < 0 ||
			(node.Level != GeographyLevelRegion && node.Level != GeographyLevelCity && node.Level != GeographyLevelArea) {
			return ErrInvalidGeographyRequest
		}
		if _, exists := nodes[node.Code]; exists {
			return ErrInvalidGeographyRequest
		}
		if node.Level == GeographyLevelRegion && node.ParentCode != nil {
			return ErrInvalidGeographyRequest
		}
		if node.Level != GeographyLevelRegion && (node.ParentCode == nil || strings.TrimSpace(*node.ParentCode) == "") {
			return ErrInvalidGeographyRequest
		}
		if len(node.Labels) != len(locales) {
			return ErrInvalidGeographyRequest
		}
		for locale, label := range node.Labels {
			normalized := normalizeMarketLocale(locale)
			if _, ok := locales[normalized]; !ok || normalized != locale ||
				strings.TrimSpace(label) == "" || len(label) > 160 {
				return ErrInvalidGeographyRequest
			}
		}
		for locale := range locales {
			if _, ok := node.Labels[locale]; !ok {
				return ErrInvalidGeographyRequest
			}
		}
		nodes[node.Code] = node
	}
	for _, node := range document.Nodes {
		if node.ParentCode == nil {
			continue
		}
		parent, exists := nodes[*node.ParentCode]
		if !exists || parent.Active == nil {
			return ErrInvalidGeographyRequest
		}
		switch node.Level {
		case GeographyLevelCity:
			if parent.Level != GeographyLevelRegion {
				return ErrInvalidGeographyRequest
			}
		case GeographyLevelArea:
			if parent.Level != GeographyLevelCity {
				return ErrInvalidGeographyRequest
			}
		default:
			return ErrInvalidGeographyRequest
		}
	}
	return nil
}

func (catalog GeographyCatalog) ResolvePage(market MarketConfig, requestedLocale, parentCode string, limit, offset int) (GeographyPage, error) {
	if catalog.MarketCode != strings.ToUpper(strings.TrimSpace(market.Code)) ||
		catalog.DefaultLocale != normalizeMarketLocale(market.DefaultLocale) ||
		len(catalog.nodes) == 0 {
		return GeographyPage{}, ErrGeographyCatalogUnavailable
	}
	marketLocales := make(map[string]struct{}, len(market.Locales))
	for _, locale := range market.Locales {
		marketLocales[normalizeMarketLocale(locale)] = struct{}{}
	}
	for _, locale := range catalog.SupportedLocales {
		if _, ok := marketLocales[locale]; !ok {
			return GeographyPage{}, ErrGeographyCatalogUnavailable
		}
	}
	if limit < 1 || limit > maxGeographyPageLimit || offset < 0 || offset > maxGeographyOffset {
		return GeographyPage{}, ErrInvalidGeographyRequest
	}
	locale := normalizeMarketLocale(requestedLocale)
	if requestedLocale != "" && !marketLocalePattern.MatchString(locale) {
		return GeographyPage{}, ErrInvalidGeographyRequest
	}
	if _, supported := catalogLocaleSet(catalog)[locale]; !supported {
		locale = catalog.DefaultLocale
	}
	parentCode = strings.TrimSpace(parentCode)
	if parentCode != "" {
		parent, exists := catalog.nodes[parentCode]
		if !exists || !catalog.nodeVisible(parentCode) {
			return GeographyPage{}, ErrGeographyNodeUnavailable
		}
		if parent.Level == GeographyLevelArea {
			return GeographyPage{}, ErrGeographyNodeUnavailable
		}
	}

	nodes := make([]GeographyNode, 0)
	for code, node := range catalog.nodes {
		if !*node.Active || !sameOptionalCode(node.ParentCode, parentCode) || !catalog.nodeVisible(code) {
			continue
		}
		nodes = append(nodes, GeographyNode{
			Code: node.Code, ParentCode: node.ParentCode, Level: node.Level,
			Label: node.Labels[locale], SortOrder: *node.SortOrder,
		})
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].SortOrder != nodes[j].SortOrder {
			return nodes[i].SortOrder < nodes[j].SortOrder
		}
		return nodes[i].Code < nodes[j].Code
	})
	total := len(nodes)
	start := offset
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	pageNodes := append([]GeographyNode(nil), nodes[start:end]...)
	page := GeographyPage{
		MarketCode: catalog.MarketCode, CatalogVersion: catalog.CatalogVersion,
		ResolvedLocale: locale, Nodes: pageNodes, Limit: limit, Offset: offset, Total: total,
	}
	if end < total {
		next := end
		page.NextOffset = &next
	}
	return page, nil
}

func catalogLocaleSet(catalog GeographyCatalog) map[string]struct{} {
	set := make(map[string]struct{}, len(catalog.SupportedLocales))
	for _, locale := range catalog.SupportedLocales {
		set[locale] = struct{}{}
	}
	return set
}

func sameOptionalCode(parent *string, expected string) bool {
	if parent == nil {
		return expected == ""
	}
	return *parent == expected
}

func (catalog GeographyCatalog) nodeVisible(code string) bool {
	current, exists := catalog.nodes[code]
	for exists {
		if current.Active == nil || !*current.Active {
			return false
		}
		if current.ParentCode == nil {
			return true
		}
		current, exists = catalog.nodes[*current.ParentCode]
	}
	return false
}
