// Package explain defines the optional device explanation hook.
package explain

import (
	"context"

	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

// Explainer turns a device's facts into a free-text explanation.
type Explainer interface {
	Explain(ctx context.Context, dev model.Device) (string, error)
}
