package providers

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha512"
	"sync"
)

// opPoolKeySize is the length in bytes of the per-process HMAC key for the client pool.
const opPoolKeySize = 32

// opClientPool shares one native SDK client, and so one cache, per service-account token for
// the whole process. Atmos rebuilds its store registry whenever it reloads configuration (for
// example once per component instance in `atmos secret list --verify`, or for a nested component
// lookup), and without the pool each rebuild would start a new client with an empty cache.
//
// Clients are keyed by an HMAC-SHA-512 of the token under a random key made once per process,
// never by the token itself. The digest means nothing outside this process and cannot be checked
// against a guessed token offline.
type opClientPool struct {
	once    sync.Once
	key     []byte
	keyErr  error
	mu      sync.Mutex
	clients map[string]*sdkClient
}

var sdkClientPool opClientPool

// client returns the shared client for token, creating it on first use. A client whose
// initialization failed is replaced, so a later store retries instead of inheriting the error.
// If the process cannot make a random key, it returns an unshared client: correct, just without
// reuse.
func (p *opClientPool) client(token string) *sdkClient {
	key, ok := p.keyFor(token)
	if !ok {
		return newSDKClient(token)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.clients == nil {
		p.clients = map[string]*sdkClient{}
	}
	if c, found := p.clients[key]; found && !c.failed.Load() {
		return c
	}
	c := newSDKClient(token)
	p.clients[key] = c
	return c
}

// keyFor returns the pool key for token.
func (p *opClientPool) keyFor(token string) (string, bool) {
	p.once.Do(func() {
		p.key = make([]byte, opPoolKeySize)
		_, p.keyErr = rand.Read(p.key)
	})
	if p.keyErr != nil {
		return "", false
	}
	mac := hmac.New(sha512.New, p.key)
	mac.Write([]byte(token))
	return string(mac.Sum(nil)), true
}
