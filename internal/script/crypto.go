// crypto.go — ezx.crypto: native hashing/encoding helpers (sha256sum/base64
// replacements). All implemented with the Go standard library — no external
// programs.
package script

import "github.com/supanadit/ezx/crypto"

// CryptoModule exposes ezx.crypto over crypto.Service.
type CryptoModule struct{ *crypto.Service }

// NewCryptoModule returns a CryptoModule backed by the given crypto service.
func NewCryptoModule(svc *crypto.Service) *CryptoModule {
	return &CryptoModule{Service: svc}
}
