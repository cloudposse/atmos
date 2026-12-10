package output

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRecordRead(t *testing.T) {
	ResetReads()
	t.Cleanup(ResetReads)
	require.Empty(t, Reads())

	set := Set{Type: "container", Values: map[string]Value{"image": {Value: "app:1", Kind: KeyIdentifying}}}
	RecordRead(ComponentRef{Component: "app-image", Stack: "prod"}, &set, nil)
	RecordRead(ComponentRef{Component: "vpc", Stack: "prod"}, nil, errors.New("registry unreachable"))

	got := Reads()
	require.Len(t, got, 2)
	assert.Equal(t, "app-image", got[0].Component)
	assert.Equal(t, "container", got[0].Type)
	assert.Equal(t, "app:1", got[0].Values["image"].Value)
	assert.Empty(t, got[0].Err)
	assert.Equal(t, "vpc", got[1].Component)
	assert.Equal(t, "registry unreachable", got[1].Err)
	assert.Nil(t, got[1].Values)

	// The record is a copy in both directions.
	set.Values["image"] = Value{Value: "changed"}
	got[0].Values["image"] = Value{Value: "mutated"}
	again := Reads()
	assert.Equal(t, "app:1", again[0].Values["image"].Value)

	ResetReads()
	assert.Empty(t, Reads())
}
