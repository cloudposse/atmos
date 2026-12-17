package schema

import (
	"errors"
	"fmt"
)

// ErrInvalidCICommentsBehavior indicates an unsupported ci.comments.behavior value.
var ErrInvalidCICommentsBehavior = errors.New("invalid ci.comments.behavior")

// Validate rejects an unsupported ci.comments.behavior when the configuration is loaded, so a typo
// fails fast instead of only surfacing as a warning when a pull request comment is posted.
// An empty value is valid and means upsert.
func (c CICommentsConfig) Validate() error {
	switch c.Behavior {
	case "", "create", "update", "upsert":
		return nil
	default:
		return fmt.Errorf("%w: %q (want create, update, or upsert)", ErrInvalidCICommentsBehavior, c.Behavior)
	}
}
