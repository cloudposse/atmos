package container

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInternalInstanceID(t *testing.T) {
	cid, nid := strings.Repeat("a", 64), strings.Repeat("b", 64)
	service := `{"Id":"` + cid + `","Config":{"Labels":{"tools.atmos.instance":"local/emulator/gitea"}},
 "State":{"Running":true},"NetworkSettings":{"Ports":{"3000/tcp":null},
 "Networks":{"private":{"NetworkID":"` + nid + `"}}}}`
	network := `{"Id":"` + nid + `","Name":"private","Internal":true,"Containers":{"` + cid + `":{}}}`
	for _, tc := range []struct{ name, container, bridge string }{
		{"verified", service, network},
		{"missing-container", "", network},
		{"missing-network", service, ""},
		{"wrong-instance", strings.Replace(service, "gitea", "other", 1), network},
		{"stopped", strings.Replace(service, "true", "false", 1), network},
		{"published", strings.Replace(service, "null", "[{}]", 1), network},
		{"dual", strings.Replace(service, `"private":`, `"other":{},"private":`, 1), network},
		{"wrong-network", strings.Replace(service, "private", "other", 1), network},
		{"external", service, strings.Replace(network, "true", "false", 1)},
		{"replaced", service, strings.Replace(network, nid, cid, 1)},
		{"missing-member", service, strings.Replace(network, cid, nid, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := internalInstanceID(cid[:12], "local/emulator/gitea", "private", func(kind, target string) ([]byte, error) {
				data := tc.container
				if kind == "network" {
					require.Equal(t, nid, target)
					data = tc.bridge
				} else {
					require.Equal(t, cid[:12], target)
				}
				if data == "" {
					return nil, errors.New("inspect failed")
				}
				return []byte(data), nil
			})
			if tc.name == "verified" {
				require.NoError(t, err)
				require.Equal(t, cid, got)
				return
			}
			require.Error(t, err)
			require.Empty(t, got)
		})
	}
}
