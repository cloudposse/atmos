//go:build !windows

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestConfigChangeAtReadinessIsObserved(t *testing.T) {
	p := newPaths(t)
	createFileKey(t, p, "a")
	updated := make(chan error, 1)
	h := startDaemon(t, p, func(o *Options) {
		ready := o.Ready
		o.Ready = func() {
			updated <- UpsertIdentity(p.AgentConfigFile(), ident("a", AllowSigning))
			ready()
		}
	})
	require.NoError(t, <-updated)
	require.Eventually(t, func() bool {
		return CheckSocket(context.Background(), h.socket("a"), nil) == nil
	}, 5*time.Second, 25*time.Millisecond)
}
