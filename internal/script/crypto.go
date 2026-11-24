// crypto.go — ezx.crypto: native hashing/encoding helpers (sha256sum/base64
// replacements). All implemented with the Go standard library — no external
// programs.
package script

// CryptoService is the consumer-owned port for hashing and encoding (R10).
type CryptoService interface {
	Sha256(value string) (string, error)
	Sha256File(path string) (string, error)
	Base64Encode(value string) (string, error)
	Base64Decode(value string) (string, error)
	RandomHex(n int) (string, error)
}

// CryptoModule exposes ezx.crypto.
type CryptoModule struct{ CryptoService }

// NewCryptoModule returns a CryptoModule backed by the given crypto port.
func NewCryptoModule(svc CryptoService) *CryptoModule {
	return &CryptoModule{CryptoService: svc}
}
