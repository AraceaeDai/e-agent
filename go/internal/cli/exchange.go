package cli

import (
	"errors"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

var transcript = template.Must(template.New("transcript").Parse(`<!doctype html>
<html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Name}} · e-agent</title>
<style>body{margin:3em auto;padding:0 1rem;max-width:52rem;font:16px/1.6 system-ui;color:#162f33}article{border-top:1px solid #ccdada;padding:1rem 0}b{color:#09675b}pre{white-space:pre-wrap;overflow-wrap:anywhere;font-size:1rem}</style>
<h1>{{if .Name}}{{.Name}}{{else}}e-agent{{end}}</h1>
{{range .History}}<article><b>{{.Role}}</b><pre>{{.Text}}</pre>{{range .Calls}}<pre>{{.Fn.Name}} {{.Fn.Arguments}}</pre>{{end}}{{range .Parts}}{{if eq .Type "image"}}[图片]{{else}}{{.Text}}{{end}}{{end}}</article>{{end}}</html>`))

func openExchange(a *sdk.Agent, path string, write bool) (*os.File, error) {
	if filepath.IsAbs(path) {
		rel, err := filepath.Rel(a.Root, path)
		if err != nil {
			return nil, err
		}
		path = rel
	}
	root, err := os.OpenRoot(a.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if write {
		return root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	}
	return root.Open(path)
}

func exportSession(a *sdk.Agent, path string) string {
	if path == "" {
		path = "session-" + a.ID + ".html"
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".html" && ext != ".jsonl" {
		return "请选择 .html 或 .jsonl 文件"
	}
	f, err := openExchange(a, path, true)
	if err != nil {
		return err.Error()
	}
	if ext == ".html" {
		err = transcript.Execute(f, &a.Session)
	} else {
		err = a.WriteJSONL(f)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return "导出未完成，请检查目标文件 " + err.Error()
	}
	return "已导出 " + path + "（明文，分享前请检查敏感信息）"
}

func importSession(a *sdk.Agent, path string) (session.Session, error) {
	f, err := openExchange(a, path, false)
	if err != nil {
		return session.Session{}, err
	}
	defer f.Close()
	const limit = 256 << 20
	st, err := f.Stat()
	if err != nil {
		return session.Session{}, err
	}
	if !st.Mode().IsRegular() || st.Size() > limit {
		return session.Session{}, errors.New("请选择不超过 256 MiB 的普通 JSONL 文件")
	}
	next, err := session.ReadJSONL(io.LimitReader(f, limit))
	if err != nil {
		return session.Session{}, err
	}
	next.Metadata = a.Metadata
	return next, nil
}
