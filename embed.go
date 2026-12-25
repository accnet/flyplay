// Package flyarcade embeds all runtime assets so the server ships as one binary.
package flyarcade

import "embed"

//go:embed web/static all:web/templates migrations sdk docs/SDK.md docs/GAME-FORMAT.md
var Assets embed.FS

// Version is the application version (overridable with -ldflags).
var Version = "1.0.0"

// SDKVersion is the version of the bundled game SDK.
const SDKVersion = "1.0.0"

// ProtocolVersion is the host<->game message protocol version.
const ProtocolVersion = 1
