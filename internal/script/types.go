package script

import _ "embed"

// TypesDeclaration holds the embedded TypeScript declaration file (ezx.d.ts)
// describing the require("ezx") / import ... from "ezx" host API surface.
//
//go:embed ezx.d.ts
var TypesDeclaration string
