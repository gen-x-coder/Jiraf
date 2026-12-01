package main

import (
	"embed"
	"io/fs"
	"log"
	"os"
	"path/filepath"
)

//go:embed assets/www/*.html
var wwwFiles embed.FS

// ensureWWW zet de voorbeeldpagina's in de statische map als ze daar nog niet staan.
func ensureWWW(dir string) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("Map %s kon niet worden gemaakt: %v", dir, err)
		return
	}
	entries, _ := fs.ReadDir(wwwFiles, "assets/www")
	for _, e := range entries {
		target := filepath.Join(dir, e.Name())
		if _, err := os.Stat(target); err == nil {
			continue
		}
		b, _ := wwwFiles.ReadFile("assets/www/" + e.Name())
		if err := os.WriteFile(target, b, 0o644); err == nil {
			log.Printf("Voorbeeldpagina geschreven: %s", target)
		}
	}
}
