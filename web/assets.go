//go:build !embed_ui

package web

import "os"

var Assets = os.DirFS("web/dist")
