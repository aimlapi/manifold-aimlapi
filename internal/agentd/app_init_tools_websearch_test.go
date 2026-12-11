package agentd

import (
	"testing"

	"manifold/internal/config"
	"manifold/internal/tools"
)

func hasToolSchema(reg tools.Registry, name string) bool {
	for _, s := range reg.Schemas() {
		if s.Name == name {
			return true
		}
	}
	return false
}

func TestRegisterWebSearchToolRequiresAIMLAPIKey(t *testing.T) {
	reg := tools.NewRegistry()
	registerWebSearchTool(reg, &config.Config{})
	if hasToolSchema(reg, "web_search") {
		t.Fatal("web_search must stay unregistered without web.aimlapiKey")
	}

	cfg := &config.Config{}
	cfg.Web.AIMLAPIKey = "test-key"
	reg = tools.NewRegistry()
	registerWebSearchTool(reg, cfg)
	if !hasToolSchema(reg, "web_search") {
		t.Fatal("expected web_search to be registered when web.aimlapiKey is set")
	}
}
