package pipeline

import "strings"

const (
	ConstraintFrontendOnly = "frontend_only"
	ConstraintNoBackend    = "no_backend_changes"
	ConstraintMockDataOnly = "mock_data_only"
)

func inferHardConstraints(parts ...string) []string {
	text := strings.ToLower(strings.Join(parts, "\n"))
	var constraints []string
	if containsAny(text,
		"仅前端", "只改前端", "只修改前端", "前端即可", "前端假数据",
		"frontend only", "front-end only", "client only", "ui only",
	) {
		constraints = append(constraints, ConstraintFrontendOnly)
	}
	if containsAny(text,
		"不改后端", "不动后端", "不要改后端", "无需后端", "不需要后端", "不改后台",
		"no backend", "do not change backend", "don't change backend", "without backend",
	) {
		constraints = append(constraints, ConstraintNoBackend)
	}
	if containsAny(text,
		"假数据", "模拟数据", "mock 数据", "mock data", "fake data", "fixture",
	) {
		constraints = append(constraints, ConstraintMockDataOnly)
	}
	if hasString(constraints, ConstraintFrontendOnly) && !hasString(constraints, ConstraintNoBackend) {
		constraints = append(constraints, ConstraintNoBackend)
	}
	return uniqueStrings(constraints)
}

func mergeConstraints(existing []string, inferred []string) []string {
	out := append([]string{}, existing...)
	out = append(out, inferred...)
	return uniqueStrings(out)
}

func hasConstraint(constraints []string, want string) bool {
	return hasString(constraints, want)
}

func pathAllowedByConstraints(path string, constraints []string) bool {
	if len(constraints) == 0 {
		return true
	}
	clean, ok := normalizeGeneratedPath(path)
	if !ok {
		return false
	}
	if hasConstraint(constraints, ConstraintNoBackend) && isBackendPath(clean) {
		return false
	}
	if hasConstraint(constraints, ConstraintFrontendOnly) && !isFrontendPath(clean) {
		return false
	}
	return true
}

func filterPathsByConstraints(paths []string, constraints []string) []string {
	if len(paths) == 0 || len(constraints) == 0 {
		return paths
	}
	var out []string
	for _, path := range paths {
		if pathAllowedByConstraints(path, constraints) {
			out = append(out, path)
		}
	}
	return uniqueStrings(out)
}

func filterGeneratedFilesByConstraints(files map[string]string, constraints []string) map[string]string {
	if len(files) == 0 || len(constraints) == 0 {
		return files
	}
	out := make(map[string]string, len(files))
	for path, content := range files {
		if pathAllowedByConstraints(path, constraints) {
			out[path] = content
		}
	}
	return out
}

func filterSubTasksByConstraints(tasks []map[string]interface{}, constraints []string) []map[string]interface{} {
	if len(tasks) == 0 || len(constraints) == 0 {
		return tasks
	}
	out := make([]map[string]interface{}, 0, len(tasks))
	for _, task := range tasks {
		cp := make(map[string]interface{}, len(task))
		for k, v := range task {
			cp[k] = v
		}
		cp["file_paths"] = filterPathsByConstraints(ExtractStringSlice(cp, "file_paths"), constraints)
		out = append(out, cp)
	}
	return out
}

func containsAny(text string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(text, strings.ToLower(needle)) {
			return true
		}
	}
	return false
}

func hasString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func isBackendPath(path string) bool {
	p := strings.ToLower(strings.ReplaceAll(path, "\\", "/"))
	return strings.HasPrefix(p, "backend/") ||
		strings.HasPrefix(p, "server/") ||
		strings.HasPrefix(p, "api/") ||
		strings.HasPrefix(p, "migrations/") ||
		strings.HasPrefix(p, "controllers/") ||
		strings.HasPrefix(p, "models/") ||
		strings.HasPrefix(p, "routes/") ||
		strings.Contains(p, "/backend/") ||
		strings.Contains(p, "/server/")
}

func isFrontendPath(path string) bool {
	p := strings.ToLower(strings.ReplaceAll(path, "\\", "/"))
	return strings.HasPrefix(p, "frontend/") ||
		strings.HasPrefix(p, "client/") ||
		strings.HasPrefix(p, "web/") ||
		strings.HasPrefix(p, "desktop-app/frontend/") ||
		strings.HasPrefix(p, "src/")
}
