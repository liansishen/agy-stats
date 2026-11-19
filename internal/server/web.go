package server

import "embed"

//go:embed web/index.html web/app.css web/app.js
var webFS embed.FS
