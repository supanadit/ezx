package script

// RouteService is the consumer-owned port for user-defined HTTP routes (R10).
type RouteService interface {
	Get(path string, handler any) error
	Post(path string, handler any) error
	Put(path string, handler any) error
	Delete(path string, handler any) error
}

// RouteModule exposes ezx.api: user-defined HTTP routes on the same server that
// serves the built-in health endpoints. Scripts bind any path to a function
// handler; the handler's return value is JSON-encoded into the response.
//
//	const { api, scheduler } = require("ezx");
//	api.post("/backup/full", () => { scheduler.trigger("backup-full"); return { ok: true }; });
//
// Handlers run on HTTP goroutines. The bootstrap script blocks in chain.run
// once routes are registered, so the runtime is not executing script code
// concurrently.
type RouteModule struct{ RouteService }

// NewRouteModule returns a RouteModule backed by the given route port.
func NewRouteModule(svc RouteService) *RouteModule {
	return &RouteModule{RouteService: svc}
}
