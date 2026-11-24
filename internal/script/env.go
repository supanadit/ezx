package script

// EnvService is the consumer-owned port for environment-variable lookups (R10).
type EnvService interface {
	Get(name string, def ...string) string
	Has(name string) bool
	IsTruthy(name string, def ...string) bool
	NormalizeBool(value string) string
	All() map[string]string
	Int(name string, def ...int) (int, error)
	Bool(name string, def ...bool) bool
	List(name, sep string, def ...[]string) []string
}

// EnvModule exposes ezx.env: environment variable lookup helpers to scripts.
type EnvModule struct{ EnvService }

// NewEnvModule returns an EnvModule backed by the given environment port.
func NewEnvModule(svc EnvService) *EnvModule {
	return &EnvModule{EnvService: svc}
}
