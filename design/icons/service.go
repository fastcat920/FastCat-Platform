package icons

import _ "embed"

// ServicePaths holds only the bundled 24-point Material icon outlines used by
// the native service screens. See service/Attribution.txt for the license.
//
//go:embed service/ServiceIcons.json
var ServicePaths []byte
