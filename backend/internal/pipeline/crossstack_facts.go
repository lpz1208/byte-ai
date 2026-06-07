package pipeline

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/super-individual/backend/internal/workspace"
)

// CrossStackFacts describes real cross-stack facts discovered from a project.
type CrossStackFacts struct {
	BackendModels       []BackendModel       `json:"backend_models"`
	APIRoutes           []APIRoute           `json:"api_routes"`
	ResponseShapes      []ResponseShape      `json:"response_shapes"`
	FrontendAPICalls    []FrontendAPICall    `json:"frontend_api_calls"`
	FrontendFieldUsages []FrontendFieldUsage `json:"frontend_field_usages"`
	TypeDefinitions     []TypeDefinition     `json:"type_definitions"`
	MockFixtures        []FixtureReference   `json:"mock_fixtures"`
	TestFixtures        []FixtureReference   `json:"test_fixtures"`
	Adapters            []string             `json:"adapters"`
	Summary             string               `json:"summary"`
}

type BackendModel struct {
	Name   string   `json:"name"`
	File   string   `json:"file"`
	Fields []string `json:"fields"`
	Kind   string   `json:"kind"`
}

type APIRoute struct {
	Method     string `json:"method"`
	Path       string `json:"path"`
	File       string `json:"file"`
	Framework  string `json:"framework"`
	HandlerRef string `json:"handler_ref,omitempty"`
}

type ResponseShape struct {
	File   string   `json:"file"`
	Keys   []string `json:"keys"`
	Source string   `json:"source"`
}

type FrontendAPICall struct {
	File   string `json:"file"`
	Method string `json:"method"`
	URL    string `json:"url"`
	Kind   string `json:"kind"`
}

type FrontendFieldUsage struct {
	File     string `json:"file"`
	Object   string `json:"object"`
	Field    string `json:"field"`
	LineHint string `json:"line_hint,omitempty"`
}

type TypeDefinition struct {
	Name   string   `json:"name"`
	File   string   `json:"file"`
	Fields []string `json:"fields"`
	Kind   string   `json:"kind"`
}

type FixtureReference struct {
	File   string   `json:"file"`
	Kind   string   `json:"kind"`
	Fields []string `json:"fields"`
}

// CrossStackScanner extracts facts with lightweight adapter-based static scans.
type CrossStackScanner struct {
	ws *workspace.Workspace
}

func NewCrossStackScanner(ws *workspace.Workspace) *CrossStackScanner {
	return &CrossStackScanner{ws: ws}
}

func (s *CrossStackScanner) Scan() (*CrossStackFacts, error) {
	if s == nil || s.ws == nil {
		return nil, fmt.Errorf("crossstack facts: workspace is nil")
	}
	files, err := s.ws.ListFiles()
	if err != nil {
		return nil, err
	}
	facts := &CrossStackFacts{Adapters: []string{"js-ts-lightweight"}}
	for _, f := range files {
		if f.IsDir || !isCodeLikeForFacts(f.Path) {
			continue
		}
		result, err := s.ws.ReadFile(f.Path)
		if err != nil || result.Error != "" {
			continue
		}
		content := result.Content
		facts.BackendModels = append(facts.BackendModels, scanModels(f.Path, content)...)
		facts.APIRoutes = append(facts.APIRoutes, scanRoutes(f.Path, content)...)
		facts.ResponseShapes = append(facts.ResponseShapes, scanResponses(f.Path, content)...)
		facts.FrontendAPICalls = append(facts.FrontendAPICalls, scanAPICalls(f.Path, content)...)
		facts.FrontendFieldUsages = append(facts.FrontendFieldUsages, scanFieldUsages(f.Path, content)...)
		facts.TypeDefinitions = append(facts.TypeDefinitions, scanTypeDefinitions(f.Path, content)...)
		if isFixturePath(f.Path) {
			ref := FixtureReference{File: f.Path, Kind: fixtureKind(f.Path), Fields: scanObjectKeys(content)}
			if strings.Contains(strings.ToLower(f.Path), "test") || strings.Contains(strings.ToLower(f.Path), "spec") {
				facts.TestFixtures = append(facts.TestFixtures, ref)
			} else {
				facts.MockFixtures = append(facts.MockFixtures, ref)
			}
		}
	}
	limitFacts(facts)
	facts.Summary = facts.BuildSummary()
	return facts, nil
}

func (f *CrossStackFacts) BuildSummary() string {
	if f == nil {
		return ""
	}
	return fmt.Sprintf("models=%d routes=%d responses=%d frontend_calls=%d field_usages=%d types=%d mocks=%d tests=%d",
		len(f.BackendModels), len(f.APIRoutes), len(f.ResponseShapes), len(f.FrontendAPICalls),
		len(f.FrontendFieldUsages), len(f.TypeDefinitions), len(f.MockFixtures), len(f.TestFixtures))
}

func (f *CrossStackFacts) PromptContext(maxLen int) string {
	if f == nil {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## Cross-stack facts discovered from the real repository\n")
	if len(f.BackendModels) > 0 {
		sb.WriteString("### Backend Models\n")
		for _, m := range f.BackendModels {
			sb.WriteString(fmt.Sprintf("- %s (%s, %s): %s\n", m.Name, m.Kind, m.File, strings.Join(m.Fields, ", ")))
		}
	}
	if len(f.APIRoutes) > 0 {
		sb.WriteString("### API Routes\n")
		for _, r := range f.APIRoutes {
			sb.WriteString(fmt.Sprintf("- %s %s (%s)\n", r.Method, r.Path, r.File))
		}
	}
	if len(f.FrontendAPICalls) > 0 {
		sb.WriteString("### Frontend API Calls\n")
		for _, c := range f.FrontendAPICalls {
			sb.WriteString(fmt.Sprintf("- %s %s in %s\n", c.Method, c.URL, c.File))
		}
	}
	if len(f.FrontendFieldUsages) > 0 {
		sb.WriteString("### Frontend Field Usages\n")
		for _, u := range f.FrontendFieldUsages {
			sb.WriteString(fmt.Sprintf("- %s.%s in %s\n", u.Object, u.Field, u.File))
		}
	}
	if len(f.TypeDefinitions) > 0 {
		sb.WriteString("### Type Definitions\n")
		for _, t := range f.TypeDefinitions {
			sb.WriteString(fmt.Sprintf("- %s (%s): %s\n", t.Name, t.File, strings.Join(t.Fields, ", ")))
		}
	}
	return TruncateString(sb.String(), maxLen)
}

func isCodeLikeForFacts(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".js", ".jsx", ".ts", ".tsx", ".vue", ".json", ".prisma":
		return true
	default:
		return false
	}
}

func scanModels(path, content string) []BackendModel {
	var out []BackendModel
	if strings.Contains(content, "sequelize.define") || strings.Contains(content, "DataTypes.") {
		name := baseName(path)
		if m := regexp.MustCompile(`sequelize\.define\(['"]([^'"]+)`).FindStringSubmatch(content); len(m) > 1 {
			name = m[1]
		}
		out = append(out, BackendModel{Name: name, File: path, Kind: "sequelize", Fields: unique(firstSubmatches(regexp.MustCompile(`(?m)\b([A-Za-z_][A-Za-z0-9_]*)\s*:\s*\{?\s*(?:type\s*:\s*)?DataTypes\.`), content))})
	}
	for _, m := range regexp.MustCompile(`(?s)model\s+([A-Za-z_][A-Za-z0-9_]*)\s*\{(.*?)\}`).FindAllStringSubmatch(content, -1) {
		out = append(out, BackendModel{Name: m[1], File: path, Kind: "prisma", Fields: scanPrismaFields(m[2])})
	}
	if strings.Contains(content, "new mongoose.Schema") || strings.Contains(content, "Schema({") {
		out = append(out, BackendModel{Name: baseName(path), File: path, Kind: "mongoose", Fields: scanObjectKeys(content)})
	}
	if strings.Contains(content, "@Entity") || strings.Contains(content, "Entity(") {
		out = append(out, BackendModel{Name: baseName(path), File: path, Kind: "typeorm", Fields: firstSubmatches(regexp.MustCompile(`(?m)(?:@Column[^\n]*\n\s*)?([A-Za-z_][A-Za-z0-9_]*)\s*[!:]\s*`), content)})
	}
	return out
}

func scanRoutes(path, content string) []APIRoute {
	var out []APIRoute
	patterns := []struct {
		re        *regexp.Regexp
		framework string
	}{
		{regexp.MustCompile(`(?m)(?:router|app)\.(get|post|put|patch|delete)\(\s*['"]([^'"]+)['"]\s*,?\s*([^,\n)]*)`), "express-like"},
		{regexp.MustCompile(`(?m)\.(Get|Post|Put|Patch|Delete)\(\s*['"]([^'"]+)['"]\s*,?\s*([^,\n)]*)`), "gin-like"},
	}
	for _, p := range patterns {
		for _, m := range p.re.FindAllStringSubmatch(content, -1) {
			out = append(out, APIRoute{Method: strings.ToUpper(m[1]), Path: m[2], File: path, Framework: p.framework, HandlerRef: strings.TrimSpace(m[3])})
		}
	}
	return out
}

func scanResponses(path, content string) []ResponseShape {
	var out []ResponseShape
	for _, m := range regexp.MustCompile(`(?s)(?:res\.json|ctx\.body\s*=|c\.JSON)\s*\(?\s*(?:\d+\s*,\s*)?\{(.*?)\}`).FindAllStringSubmatch(content, -1) {
		keys := scanObjectKeys("{" + m[1] + "}")
		if len(keys) > 0 {
			out = append(out, ResponseShape{File: path, Keys: keys, Source: "json_response"})
		}
	}
	return out
}

func scanAPICalls(path, content string) []FrontendAPICall {
	var out []FrontendAPICall
	for _, m := range regexp.MustCompile(`fetch\(\s*([`+"`"+`'" ]?[^,)\n]+)`).FindAllStringSubmatch(content, -1) {
		out = append(out, FrontendAPICall{File: path, Method: "GET", URL: cleanURLExpr(m[1]), Kind: "fetch"})
	}
	for _, m := range regexp.MustCompile(`axios\.(get|post|put|patch|delete)\(\s*([`+"`"+`'" ]?[^,)\n]+)`).FindAllStringSubmatch(content, -1) {
		out = append(out, FrontendAPICall{File: path, Method: strings.ToUpper(m[1]), URL: cleanURLExpr(m[2]), Kind: "axios"})
	}
	return out
}

func scanFieldUsages(path, content string) []FrontendFieldUsage {
	var out []FrontendFieldUsage
	for _, m := range regexp.MustCompile(`\b(article|user|profile|comment|tag|item|data|props)\.([A-Za-z_][A-Za-z0-9_]*)`).FindAllStringSubmatch(content, -1) {
		out = append(out, FrontendFieldUsage{File: path, Object: m[1], Field: m[2]})
	}
	for _, m := range regexp.MustCompile(`(?m)const\s*\{([^}]+)\}\s*=\s*(article|user|profile|comment|props)`).FindAllStringSubmatch(content, -1) {
		for _, field := range strings.Split(m[1], ",") {
			field = strings.TrimSpace(strings.Split(field, ":")[0])
			if field != "" {
				out = append(out, FrontendFieldUsage{File: path, Object: m[2], Field: field})
			}
		}
	}
	return dedupeFieldUsages(out)
}

func scanTypeDefinitions(path, content string) []TypeDefinition {
	var out []TypeDefinition
	for _, m := range regexp.MustCompile(`(?s)(?:export\s+)?interface\s+([A-Za-z_][A-Za-z0-9_]*)\s*\{(.*?)\}`).FindAllStringSubmatch(content, -1) {
		out = append(out, TypeDefinition{Name: m[1], File: path, Kind: "interface", Fields: scanTSFields(m[2])})
	}
	for _, m := range regexp.MustCompile(`(?s)(?:export\s+)?type\s+([A-Za-z_][A-Za-z0-9_]*)\s*=\s*\{(.*?)\}`).FindAllStringSubmatch(content, -1) {
		out = append(out, TypeDefinition{Name: m[1], File: path, Kind: "type", Fields: scanTSFields(m[2])})
	}
	return out
}

func scanPrismaFields(body string) []string {
	var fields []string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") || strings.HasPrefix(line, "@@") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) >= 2 && regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`).MatchString(parts[0]) {
			fields = append(fields, parts[0])
		}
	}
	return unique(fields)
}

func scanObjectKeys(content string) []string {
	var keys []string
	for _, m := range regexp.MustCompile(`(?m)([A-Za-z_][A-Za-z0-9_]*)\s*:`).FindAllStringSubmatch(content, -1) {
		keys = append(keys, m[1])
	}
	return unique(keys)
}

func scanTSFields(body string) []string {
	var fields []string
	for _, m := range regexp.MustCompile(`(?m)([A-Za-z_][A-Za-z0-9_]*)\??\s*:`).FindAllStringSubmatch(body, -1) {
		fields = append(fields, m[1])
	}
	return unique(fields)
}

func isFixturePath(path string) bool {
	lower := strings.ToLower(path)
	return strings.Contains(lower, "mock") || strings.Contains(lower, "fixture") ||
		strings.Contains(lower, "factory") || strings.Contains(lower, "__tests__") ||
		strings.Contains(lower, ".test.") || strings.Contains(lower, ".spec.") ||
		strings.Contains(lower, "msw")
}

func fixtureKind(path string) string {
	lower := strings.ToLower(path)
	switch {
	case strings.Contains(lower, "msw"):
		return "msw"
	case strings.Contains(lower, "factory"):
		return "factory"
	case strings.Contains(lower, "fixture"):
		return "fixture"
	case strings.Contains(lower, "test") || strings.Contains(lower, "spec"):
		return "test_data"
	default:
		return "mock"
	}
}

func baseName(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func cleanURLExpr(s string) string {
	return strings.Trim(strings.TrimSpace(s), "`'\" ")
}

func unique(values []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func dedupeFieldUsages(values []FrontendFieldUsage) []FrontendFieldUsage {
	seen := map[string]bool{}
	var out []FrontendFieldUsage
	for _, v := range values {
		key := v.File + "|" + v.Object + "|" + v.Field
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, v)
	}
	return out
}

func limitFacts(f *CrossStackFacts) {
	limit := func(n int, trim func(int)) {
		if n > 80 {
			trim(80)
		}
	}
	limit(len(f.BackendModels), func(n int) { f.BackendModels = f.BackendModels[:n] })
	limit(len(f.APIRoutes), func(n int) { f.APIRoutes = f.APIRoutes[:n] })
	limit(len(f.ResponseShapes), func(n int) { f.ResponseShapes = f.ResponseShapes[:n] })
	limit(len(f.FrontendAPICalls), func(n int) { f.FrontendAPICalls = f.FrontendAPICalls[:n] })
	limit(len(f.FrontendFieldUsages), func(n int) { f.FrontendFieldUsages = f.FrontendFieldUsages[:n] })
	limit(len(f.TypeDefinitions), func(n int) { f.TypeDefinitions = f.TypeDefinitions[:n] })
	limit(len(f.MockFixtures), func(n int) { f.MockFixtures = f.MockFixtures[:n] })
	limit(len(f.TestFixtures), func(n int) { f.TestFixtures = f.TestFixtures[:n] })
}

func firstSubmatches(re *regexp.Regexp, s string) []string {
	var out []string
	for _, m := range re.FindAllStringSubmatch(s, -1) {
		if len(m) > 1 {
			out = append(out, m[1])
		}
	}
	return out
}
