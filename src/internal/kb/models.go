package kb

import (
	"net/http"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
)

// errUnknownModel 前端选择了不存在的模型时返回可读错误（AppError 便于映射成 400）。
func errUnknownModel(model string) error {
	return httpapi.Error(http.StatusBadRequest, "INVALID_ARGUMENT", "未知模型："+model)
}

// modelView 可选的模型项：id 为模型名，provider 为提供方名称（如 openrouter、volc）。
type modelView struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
}

// models 返回当前配置的模型列表（去重、保持优先级顺序）。
func (s *server) models() []modelView {
	providerOf := func(baseURL string) string {
		for _, p := range s.api.Config.AI.Providers {
			if p.BaseURL == baseURL {
				return p.Name
			}
		}
		return ""
	}
	out := []modelView{}
	seen := map[string]bool{}
	for _, sp := range s.allSpecs() {
		if seen[sp.Model] {
			continue
		}
		seen[sp.Model] = true
		out = append(out, modelView{ID: sp.Model, Provider: providerOf(sp.BaseURL)})
	}
	return out
}

// doModels 返回模型选择器需要的列表；default=auto 表示自动混用。
func (s *server) doModels(w http.ResponseWriter) error {
	return httpapi.JSON(w, http.StatusOK, map[string]any{"default": "auto", "models": s.models()})
}

func (s *server) modelsTenant(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	return s.doModels(w)
}

func (s *server) modelsPlatform(w http.ResponseWriter, r *http.Request, p auth.PlatformPrincipal) error {
	return s.doModels(w)
}
