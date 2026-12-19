// Package ui embeds the dependency-free browser UI.
package ui

import "embed"

// Files holds the page, styles and ES modules.
//
//go:embed index.html theme.js app.js app.css label-syntax.js embed.js explore.js chart-schema.js navigation.js alerts.js geo-map.js map/*
var Files embed.FS
