package pipeline

import "testing"

func TestInferHardConstraintsFrontendMockNoBackend(t *testing.T) {
	constraints := inferHardConstraints("文章列表增加阅读量 icon + 数字展示，前端假数据即可，不改后端")
	for _, want := range []string{ConstraintFrontendOnly, ConstraintNoBackend, ConstraintMockDataOnly} {
		if !hasConstraint(constraints, want) {
			t.Fatalf("constraints = %v, missing %s", constraints, want)
		}
	}
}

func TestPathAllowedByFrontendOnlyConstraints(t *testing.T) {
	constraints := []string{ConstraintFrontendOnly, ConstraintNoBackend}
	if !pathAllowedByConstraints("frontend/src/routes/Article/Article.jsx", constraints) {
		t.Fatal("frontend path should be allowed")
	}
	for _, path := range []string{
		"backend/migrations/001-add-view-count.js",
		"backend/controllers/articles.js",
		"server/routes/articles.js",
	} {
		if pathAllowedByConstraints(path, constraints) {
			t.Fatalf("backend path should be rejected: %s", path)
		}
	}
}
