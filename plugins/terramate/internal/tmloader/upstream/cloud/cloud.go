// Copyright 2023 Terramate GmbH
// SPDX-License-Identifier: MPL-2.0

// Package cloud implements a client SDK for communication with the cloud API.
package cloud

import (
	"strings"

	"github.com/cloudposse/atmos/plugins/terramate/internal/tmloader/upstream/errors"
)

type (
	// Region is the Terramate Cloud region (EU, US, etc).
	Region int

	// Regions is a list of cloud regions.
	Regions []Region
)

// Available cloud locations.
const (
	// For backward compatibility we want the zero value to be the default
	// if not set in the [cloud.Client] struct.
	EU Region = iota
	US
	invalidRegion
)

// ParseRegion parses a user-supplied region name.
func ParseRegion(str string) (Region, error) {
	switch str {
	case "eu":
		return EU, nil
	case "us":
		return US, nil
	default:
		return invalidRegion, errors.E("unknown cloud region: %s", str)
	}
}

// String returns the string representation of the region.
func (r Region) String() string {
	switch r {
	case EU:
		return "eu"
	case US:
		return "us"
	default:
		panic(errors.E("invalid region", r))
	}
}

// String returns the string representation of the regions list.
func (rs Regions) String() string {
	var regions []string
	for _, r := range rs {
		regions = append(regions, r.String())
	}
	return strings.Join(regions, ", ")
}

// AvailableRegions returns a list of available cloud regions.
func AvailableRegions() Regions {
	return Regions{EU, US}
}
