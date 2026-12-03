// Package ui embeds the dependency-free browser UI.
package ui

import "embed"

// Files holds the page, styles and ES modules.
//
//go:embed index.html app.js app.css embed.js legacy.js explore.js chart-schema.js navigation.js alerts.js
var Files embed.FS
