package linkpreview

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFindURL(t *testing.T) {
	if got := FindURL("Segue o link https://maps.app.goo.gl/abc123 da loja"); got != "https://maps.app.goo.gl/abc123" {
		t.Fatalf("got %q", got)
	}
	if got := FindURL("sem link nenhum"); got != "" {
		t.Fatalf("esperava vazio, got %q", got)
	}
	// pontuação final não faz parte do link
	if got := FindURL("veja http://ex.com/a."); got != "http://ex.com/a" {
		t.Fatalf("got %q", got)
	}
}

func TestParseOGTags(t *testing.T) {
	html := `<html><head>
		<title>Fallback Title</title>
		<meta property="og:title" content="Localiza&ccedil;&atilde;o do Gran Can&aacute;rio"/>
		<meta content="Bairro planejado" property="og:description">
		<meta property="og:image" content="/thumb.png">
	</head></html>`
	title, desc, img := Parse([]byte(html))
	if title != "Localização do Gran Canário" {
		t.Fatalf("title: %q", title)
	}
	if desc != "Bairro planejado" {
		t.Fatalf("desc: %q", desc)
	}
	if img != "/thumb.png" {
		t.Fatalf("img: %q", img)
	}
}

func TestParseFallbackTitle(t *testing.T) {
	title, desc, img := Parse([]byte(`<html><head><title>So o Title</title></head></html>`))
	if title != "So o Title" || desc != "" || img != "" {
		t.Fatalf("got %q %q %q", title, desc, img)
	}
}

func _pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: 100, B: 50, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFetchMontaPreviewComThumbnail(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "thumb.png") {
			w.Header().Set("Content-Type", "image/png")
			w.Write(_pngBytes(t, 800, 400))
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html><head>
			<meta property="og:title" content="Gran Canario">
			<meta property="og:description" content="Bairro planejado">
			<meta property="og:image" content="/thumb.png">
		</head></html>`))
	}))
	defer srv.Close()

	c := NewCache(time.Hour)
	p, err := c.Get(context.Background(), srv.URL+"/loja")
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "Gran Canario" || p.Description != "Bairro planejado" {
		t.Fatalf("preview: %+v", p)
	}
	if len(p.Thumbnail) == 0 {
		t.Fatal("thumbnail vazio")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(p.Thumbnail))
	if err != nil {
		t.Fatalf("thumbnail não decodifica: %v", err)
	}
	if cfg.Width > 256 || cfg.Height > 256 {
		t.Fatalf("thumbnail grande demais: %dx%d", cfg.Width, cfg.Height)
	}

	// cache: segunda chamada não refaz o fetch da página
	if _, err := c.Get(context.Background(), srv.URL+"/loja"); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("cache não segurou: %d hits", hits.Load())
	}
}

func TestFetchSemOGImageAindaDaPreview(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html><head><title>Só título</title></head></html>`))
	}))
	defer srv.Close()
	p, err := NewCache(time.Hour).Get(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "Só título" || len(p.Thumbnail) != 0 {
		t.Fatalf("preview: %+v", p)
	}
}

func TestFetchFalhaDevolveErro(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", 500)
	}))
	defer srv.Close()
	if _, err := NewCache(time.Hour).Get(context.Background(), srv.URL); err == nil {
		t.Fatal("esperava erro")
	}
}

func TestPaginaSemTituloNenhumErro(t *testing.T) {
	// sem title e sem og: preview inútil — devolve erro para o caller
	// degradar para texto puro
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html><body>nada</body></html>`))
	}))
	defer srv.Close()
	if _, err := NewCache(time.Hour).Get(context.Background(), srv.URL); err == nil {
		t.Fatal("esperava erro para página sem título")
	}
}
