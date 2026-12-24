// Package docs makes parts of the documentation available to the program.
// SPDX-License-Identifier: AGPL-3.0-or-later
package docs

import _ "embed"

// Configuration is the configuration reference, which the assistant gets so
// that it knows what each field means.
//
//go:embed configuration.md
var Configuration string
