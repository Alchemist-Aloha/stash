package ui

import (
	"embed"
	"io/fs"
)

//go:embed all:stashflow/build
var stashFlowUIBox embed.FS
var StashFlowUIBox fs.FS

func init() {
	var err error
	StashFlowUIBox, err = fs.Sub(stashFlowUIBox, "stashflow/build")
	if err != nil {
		panic(err)
	}
}
