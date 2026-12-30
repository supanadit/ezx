package script

import "github.com/supanadit/ezx/env"

// EnvModule exposes ezx.env: environment variable lookup helpers to scripts,
// over env.Service.
type EnvModule struct{ *env.Service }

// NewEnvModule returns an EnvModule backed by the given environment service.
func NewEnvModule(svc *env.Service) *EnvModule {
	return &EnvModule{Service: svc}
}
