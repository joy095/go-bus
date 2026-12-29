package email

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	htmltpl "html/template"
	"strings"
	texttpl "text/template"

	"github.com/aarondl/authboss/v3"
)

//go:embed email-templates/*
var templates embed.FS

type loadedTemplate struct {
	html *htmltpl.Template
	text *texttpl.Template
}

type EmailRenderer struct{ loaded map[string]loadedTemplate }

var _ authboss.Renderer = (*EmailRenderer)(nil)

func NewEmailRenderer() *EmailRenderer {
	return &EmailRenderer{loaded: make(map[string]loadedTemplate)}
}

func (r *EmailRenderer) Load(names ...string) error {
	for _, name := range names {
		isHTML := strings.HasSuffix(name, "_html")
		suffix := ".txt.tpl"
		if isHTML {
			suffix = ".html.tpl"
		}
		base := strings.TrimSuffix(strings.TrimSuffix(name, "_html"), "_txt")
		b, err := templates.ReadFile("email-templates/" + base + suffix)
		if err != nil {
			return fmt.Errorf("load email template %s: %w", name, err)
		}
		if isHTML {
			t, err := htmltpl.New(name).Parse(string(b))
			if err != nil {
				return err
			}
			r.loaded[name] = loadedTemplate{html: t}
		} else {
			t, err := texttpl.New(name).Parse(string(b))
			if err != nil {
				return err
			}
			r.loaded[name] = loadedTemplate{text: t}
		}
	}
	return nil
}

func (r *EmailRenderer) Render(_ context.Context, page string, data authboss.HTMLData) ([]byte, string, error) {
	t, ok := r.loaded[page]
	if !ok {
		return nil, "", fmt.Errorf("email template %q was not loaded", page)
	}
	var out bytes.Buffer
	if t.html != nil {
		if err := t.html.Execute(&out, data); err != nil {
			return nil, "", err
		}
		return out.Bytes(), "text/html; charset=utf-8", nil
	}
	if err := t.text.Execute(&out, data); err != nil {
		return nil, "", err
	}
	return out.Bytes(), "text/plain; charset=utf-8", nil
}
