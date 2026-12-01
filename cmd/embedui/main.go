package main

import (
	"fmt"
	"os"
	"threadfin/src"
)

func main() {
	src.HTMLInit("webUI", "src", "html"+string(os.PathSeparator), "src"+string(os.PathSeparator)+"webUI.go")
	if err := src.BuildGoFile(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to build src/webUI.go: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Successfully rebuilt src/webUI.go from html/")
}
