// Package typeface supplies the same fonts as Driftmower without a browser
// dependency, CDN, cgo, or a frontend build step.
package typeface

import _ "embed"

// Inter 4.1: https://github.com/rsms/inter/releases/tag/v4.1
// Static TrueType faces are shared by browser SVG and the native Go rasterizer.
//
//go:embed Inter-Regular.ttf
var Regular []byte

//go:embed Inter-Medium.ttf
var Medium []byte

//go:embed Inter-SemiBold.ttf
var Semibold []byte

// JetBrains Mono 2.304, upstream commit
// 19371302b95d218af43299bce79ddbddd0bc364d.
//
//go:embed JetBrainsMono-Regular.ttf
var Mono []byte

//go:embed Inter-LICENSE.txt
var InterLicense []byte

//go:embed JetBrainsMono-OFL.txt
var MonoLicense []byte
