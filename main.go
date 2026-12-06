package main

import (
	"embed"
	"flag"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
)

//go:embed templates/*.html
var templatesFS embed.FS

func main() {
	addr := flag.String("addr", envOr("ADDR", ":8080"), "dirección de escucha")
	dbPath := flag.String("db", envOr("DB_PATH", "intercambio.db"), "ruta del archivo SQLite")
	flag.Parse()

	store, err := OpenStore(*dbPath)
	if err != nil {
		log.Fatal(err)
	}
	app := &App{store: store, pages: parsePages(), baseURL: strings.TrimRight(os.Getenv("BASE_URL"), "/")}
	log.Printf("escuchando en %s (db: %s)", *addr, *dbPath)
	log.Fatal(http.ListenAndServe(*addr, app.routes()))
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

var funcs = template.FuncMap{
	// host muestra "amazon.com.mx" en vez del URL completo.
	"host": func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		return strings.TrimPrefix(u.Hostname(), "www.")
	},
}

func parsePages() map[string]*template.Template {
	pages := map[string]*template.Template{}
	for _, name := range []string{"home", "admin", "participant", "person", "edit_item"} {
		pages[name] = template.Must(template.New("").Funcs(funcs).
			ParseFS(templatesFS, "templates/layout.html", "templates/"+name+".html"))
	}
	return pages
}
