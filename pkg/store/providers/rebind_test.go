package providers

import (
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	"github.com/cloudposse/atmos/pkg/store"
)

// A client initialized through one resolver must not serve reads after the store is
// rebound to another resolver with the same identity name.
func TestSetAuthContextDropsClientOnResolverChange(t *testing.T) {
	ctrl := gomock.NewController(t)
	first := store.NewMockAuthContextResolver(ctrl)
	second := store.NewMockAuthContextResolver(ctrl)

	t.Run("ssm", func(t *testing.T) {
		s := &SSMStore{identityName: "audit", authResolver: first, client: NewMockSSMClient(ctrl), awsConfig: &aws.Config{}}
		s.initOnce.Do(func() {})

		s.SetAuthContext(first, "audit")
		assert.NotNil(t, s.client, "same resolver keeps the client")

		s.SetAuthContext(second, "audit")
		assert.Equal(t, "audit", s.identityName)
		assert.Same(t, second, s.AuthResolver())
		assert.Nil(t, s.client)
		assert.Nil(t, s.awsConfig)
		assertReinitializable(t, &s.initOnce)
	})

	t.Run("secrets manager", func(t *testing.T) {
		s := &SecretsManagerStore{identityName: "audit", authResolver: first, client: newFakeSecretsManager()}
		s.initOnce.Do(func() {})

		s.SetAuthContext(second, "")
		assert.Equal(t, "audit", s.identityName)
		assert.Nil(t, s.client)
		assertReinitializable(t, &s.initOnce)
	})

	t.Run("azure key vault", func(t *testing.T) {
		s := &AzureKeyVaultStore{identityName: "audit", authResolver: first, client: &azsecrets.Client{}}
		s.initOnce.Do(func() {})

		s.SetAuthContext(second, "audit")
		assert.Nil(t, s.client)
		assertReinitializable(t, &s.initOnce)
	})

	t.Run("google secret manager", func(t *testing.T) {
		client := NewMockGSMClient(ctrl)
		client.EXPECT().Close().Return(nil)
		s := &GSMStore{identityName: "audit", authResolver: first, client: client}
		s.initOnce.Do(func() {})

		s.SetAuthContext(second, "audit")
		assert.Nil(t, s.client)
		assertReinitializable(t, &s.initOnce)
	})
}

func assertReinitializable(t *testing.T, once interface{ Do(func()) }) {
	t.Helper()
	reinitialized := false
	once.Do(func() { reinitialized = true })
	assert.True(t, reinitialized, "rebind must allow a new client initialization")
}
