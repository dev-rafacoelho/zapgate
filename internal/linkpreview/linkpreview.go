// Package linkpreview monta o cartão de link preview do WhatsApp (título,
// descrição e miniatura) a partir das tags OpenGraph da página — é o que o
// celular faz sozinho ao colar um link. Enviado via ExtendedTextMessage
// (ver wa.BuildTextPreview); qualquer falha aqui degrada para texto puro,
// nunca para erro visível ao cliente.
package linkpreview

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/gif" // registra decoders — og:image vem em formatos variados
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Limites conservadores: página e imagem são de sites de TERCEIROS.
const (
	maxHTMLBytes  = 2 << 20 // 2 MB de HTML já cobre qualquer <head>
	maxImageBytes = 8 << 20
	maxThumbDim   = 256 // px — miniatura do cartão; o WhatsApp reescala
	jpegQuality   = 70
	fetchTimeout  = 4 * time.Second
	maxCacheSize  = 512
)

// User-Agent de WhatsApp: sites como o Google Maps devolvem as og-tags para
// ele em vez de páginas de consentimento/JS puro.
const userAgent = "WhatsApp/2.23.20.0"

var urlRe = regexp.MustCompile(`https?://[^\s]+`)

// FindURL devolve a primeira URL http(s) do texto (sem a pontuação final
// colada, ex.: "veja http://x.com/a." → "http://x.com/a"); "" se não houver.
func FindURL(text string) string {
	m := urlRe.FindString(text)
	return strings.TrimRight(m, ".,;:!?)]}\"'")
}

// Preview é o cartão pronto para virar ExtendedTextMessage.
type Preview struct {
	URL          string // como apareceu no texto (MatchedText)
	CanonicalURL string // depois dos redirects
	Title        string
	Description  string
	Thumbnail    []byte // JPEG pequeno; vazio = cartão sem foto
}

// metaRe casa <meta ... property="og:X" ... content="Y" ...> nas DUAS ordens
// de atributos (property antes ou depois de content).
func metaContent(html_ []byte, prop string) string {
	pa := regexp.MustCompile(`(?is)<meta[^>]*property\s*=\s*["']` + prop + `["'][^>]*content\s*=\s*["']([^"']*)["']`)
	if m := pa.FindSubmatch(html_); m != nil {
		return html.UnescapeString(string(m[1]))
	}
	ca := regexp.MustCompile(`(?is)<meta[^>]*content\s*=\s*["']([^"']*)["'][^>]*property\s*=\s*["']` + prop + `["']`)
	if m := ca.FindSubmatch(html_); m != nil {
		return html.UnescapeString(string(m[1]))
	}
	return ""
}

var titleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

// Parse extrai (título, descrição, url da imagem) do HTML — og-tags com
// fallback no <title>. Regex de propósito: só o <head> nos interessa e uma
// dependência de parser de HTML não se paga aqui.
func Parse(htmlBytes []byte) (title, description, imageURL string) {
	title = metaContent(htmlBytes, "og:title")
	if title == "" {
		if m := titleRe.FindSubmatch(htmlBytes); m != nil {
			title = strings.TrimSpace(html.UnescapeString(string(m[1])))
		}
	}
	description = metaContent(htmlBytes, "og:description")
	imageURL = metaContent(htmlBytes, "og:image")
	return title, description, imageURL
}

// Cache de previews por URL — um disparo em massa com o mesmo link busca a
// página uma vez, não mil. TTL fixo; estoura o teto → limpa tudo (simples e
// suficiente para o volume de links distintos por hora).
type Cache struct {
	mu      sync.Mutex
	ttl     time.Duration
	entries map[string]cacheEntry
	client  *http.Client
}

type cacheEntry struct {
	preview *Preview
	expires time.Time
}

func NewCache(ttl time.Duration) *Cache {
	return &Cache{
		ttl:     ttl,
		entries: make(map[string]cacheEntry),
		client:  &http.Client{Timeout: fetchTimeout},
	}
}

// Get devolve o preview da URL (do cache ou buscando agora). Erro = não há
// cartão útil (página fora, sem título) — o caller manda texto puro.
func (c *Cache) Get(ctx context.Context, rawURL string) (*Preview, error) {
	c.mu.Lock()
	if e, ok := c.entries[rawURL]; ok && time.Now().Before(e.expires) {
		c.mu.Unlock()
		return e.preview, nil
	}
	c.mu.Unlock()

	p, err := c.fetch(ctx, rawURL)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	if len(c.entries) >= maxCacheSize {
		c.entries = make(map[string]cacheEntry)
	}
	c.entries[rawURL] = cacheEntry{preview: p, expires: time.Now().Add(c.ttl)}
	c.mu.Unlock()
	return p, nil
}

func (c *Cache) get(ctx context.Context, u string, limit int64) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "pt-BR,pt;q=0.9")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("status %d de %s", resp.StatusCode, u)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, "", err
	}
	// URL final (pós-redirects) vira a canônica do cartão
	return data, resp.Request.URL.String(), nil
}

func (c *Cache) fetch(ctx context.Context, rawURL string) (*Preview, error) {
	htmlBytes, finalURL, err := c.get(ctx, rawURL, maxHTMLBytes)
	if err != nil {
		return nil, err
	}
	title, desc, imgURL := Parse(htmlBytes)
	if title == "" {
		return nil, errors.New("página sem título — cartão seria vazio")
	}
	p := &Preview{URL: rawURL, CanonicalURL: finalURL, Title: title, Description: desc}
	if imgURL != "" {
		if abs := resolveURL(finalURL, imgURL); abs != "" {
			// Miniatura é best-effort: falhou, o cartão sai sem foto.
			if raw, _, err := c.get(ctx, abs, maxImageBytes); err == nil {
				if thumb, err := makeThumbnail(raw); err == nil {
					p.Thumbnail = thumb
				}
			}
		}
	}
	return p, nil
}

func resolveURL(base, ref string) string {
	b, err := url.Parse(base)
	if err != nil {
		return ""
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	return b.ResolveReference(r).String()
}

// makeThumbnail decodifica (png/jpeg/gif) e reduz para caber em
// maxThumbDim×maxThumbDim, reencodando em JPEG. Nearest-neighbor de
// propósito: é uma miniatura de ~256px, e assim ficamos na stdlib.
func makeThumbnail(raw []byte) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("imagem vazia")
	}
	scale := 1.0
	if w > h {
		if w > maxThumbDim {
			scale = float64(maxThumbDim) / float64(w)
		}
	} else if h > maxThumbDim {
		scale = float64(maxThumbDim) / float64(h)
	}
	nw, nh := int(float64(w)*scale), int(float64(h)*scale)
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy := b.Min.Y + y*h/nh
		for x := 0; x < nw; x++ {
			sx := b.Min.X + x*w/nw
			dst.Set(x, y, color.RGBAModel.Convert(src.At(sx, sy)))
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
