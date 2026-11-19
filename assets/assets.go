package assets

import _ "embed"

// Icon64PNG is a 64x64 transparent squircle PNG of the application icon,
// used for crisp HiDPI rendering in the custom window top bar.
//
//go:embed icon-64.png
var Icon64PNG []byte
