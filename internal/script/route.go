package script

import "github.com/supanadit/ezx/route"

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
type RouteModule struct{ *route.Service }

// NewRouteModule returns a RouteModule backed by the given route service.
func NewRouteModule(svc *route.Service) *RouteModule {
	return &RouteModule{Service: svc}
}
