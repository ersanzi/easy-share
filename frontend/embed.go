// Package frontend 为独立原生表面提供与主界面一致的设计样式。
package frontend

import _ "embed"

// StyleCSS 是主界面的样式源，原生快捷圆环复用同一套 token。
//
//go:embed src/style.css
var StyleCSS []byte
