package report

import (
	"bytes"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/sametcn99/db-benchmarks/internal/bench"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

var pages = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · db-benchmarks</title>
<style>
:root{color-scheme:light dark;--bg:#f7f8fa;--ink:#172432;--muted:#516479;--line:#ccd5df;--surface:#fff;--accent:#095d87}
@media(prefers-color-scheme:dark){:root{--bg:#111820;--ink:#e4edf5;--muted:#afbdcb;--line:#384b5f;--surface:#192532;--accent:#8cd1f5}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--ink);font:16px/1.6 Inter,system-ui,sans-serif}header,main,footer{width:min(100% - 2rem,76rem);margin:auto}header{border-bottom:1px solid var(--line);padding:1.4rem 0}nav{display:flex;align-items:center;gap:1.4rem;flex-wrap:wrap}nav strong{font-family:ui-monospace,monospace;margin-right:auto}a{color:var(--accent);text-underline-offset:.18em}a:focus-visible{outline:2px solid var(--accent);outline-offset:4px}main{padding:2.1rem 0}h1,h2,h3{line-height:1.25}h1{font-size:clamp(2rem,6vw,3.1rem);letter-spacing:-.04em;margin:.2em 0 .5em}h2{margin-top:2.4rem;font-size:1.55rem}h3{font-size:1.1rem;overflow-wrap:anywhere}p,li{max-width:78ch}footer{border-top:1px solid var(--line);padding:1.25rem 0 2.25rem;color:var(--muted)}.scroller{overflow-x:auto;border:1px solid var(--line);border-radius:.55rem;margin:1rem 0}.scroller:focus-visible{outline:2px solid var(--accent)}table{border-collapse:collapse;width:100%;background:var(--surface);font-size:.875rem;font-variant-numeric:tabular-nums}th,td{padding:.55rem .75rem;text-align:left;white-space:nowrap}th{background:var(--bg)}tr+tr td{border-top:1px solid var(--line)}code,pre{font-family:ui-monospace,monospace}pre{padding:1rem;overflow:auto;background:var(--surface);border:1px solid var(--line);border-radius:.55rem}.downloads{display:flex;gap:1rem;flex-wrap:wrap}ul{padding-left:1.4rem}
</style>
</head>
<body>
<header><nav aria-label="Main navigation"><strong>db-benchmarks</strong><a href="{{.Root}}index.html">Latest results</a><a href="{{.Root}}history.html">Run history</a><a href="https://github.com/sametcn99/db-benchmarks">GitHub</a></nav></header>
<main id="main">
{{if .Download}}<div class="downloads"><a href="{{.Download}}report.md">Markdown report</a><a href="{{.Download}}results.json">Raw JSON</a>{{if .Permanent}}<a href="{{.Download}}index.html">Permanent link</a>{{end}}</div>{{end}}
{{.Body}}
</main>
<footer>Embedded database benchmarks</footer>
</body>
</html>`))

type page struct {
	Title, Root, Download string
	Permanent             bool
	Body                  template.HTML
}

var safeID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,79}$`)

func Site(history, output string) error {
	if history == "" || output == "" {
		return fmt.Errorf("site requires history and output directories")
	}
	entries, err := os.ReadDir(history)
	if err != nil {
		return err
	}
	var runs []bench.Report
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		data, err := Read(filepath.Join(history, entry.Name(), "results.json"))
		if err != nil {
			return err
		}
		if data.Status != "Passed" || data.Profile != "full" || data.ID != entry.Name() || !safeID.MatchString(data.ID) {
			return fmt.Errorf("invalid successful history entry %q", entry.Name())
		}
		runs = append(runs, data)
	}
	if len(runs) == 0 {
		return fmt.Errorf("no full reports in history")
	}
	slices.SortFunc(runs, func(a, b bench.Report) int { return b.Started.Compare(a.Started) })
	if err := os.MkdirAll(output, 0755); err != nil {
		return err
	}
	for _, run := range runs {
		dir := filepath.Join(output, "runs", run.ID)
		if err := Write(dir, "", run); err != nil {
			return err
		}
		body, err := render(markdown(run, true))
		if err != nil {
			return err
		}
		if err := renderPage(filepath.Join(dir, "index.html"), page{run.ID, "../../", "./", false, body}); err != nil {
			return err
		}
	}
	latest := runs[0]
	dir := "runs/" + latest.ID + "/"
	latestMD := strings.Replace(markdown(latest, true), "(results.json)", "("+dir+"results.json)", 1)
	body, err := render(latestMD)
	if err != nil {
		return err
	}
	if err := renderPage(filepath.Join(output, "index.html"), page{"Latest results", "./", dir, true, body}); err != nil {
		return err
	}
	var historyMD strings.Builder
	fmt.Fprint(&historyMD, "# Run history\n\n| Started (UTC) | Run | Commit | Downloads |\n| --- | --- | --- | --- |\n")
	for _, run := range runs {
		base := "runs/" + run.ID + "/"
		fmt.Fprintf(&historyMD, "| %s | [%s](%sindex.html) | `%.12s` | [Markdown](%sreport.md) · [JSON](%sresults.json) |\n",
			run.Started.Format("2006-01-02 15:04:05"), run.ID, base, safe(run.Commit), base, base)
	}
	body, err = render(historyMD.String())
	if err != nil {
		return err
	}
	return renderPage(filepath.Join(output, "history.html"), page{"Run history", "./", "", false, body})
}

func render(md string) (template.HTML, error) {
	var body bytes.Buffer
	parser := goldmark.New(goldmark.WithExtensions(extension.Table))
	if err := parser.Convert([]byte(md), &body); err != nil {
		return "", err
	}
	// Goldmark omits raw HTML. These wrappers let keyboard users scroll wide tables.
	html := strings.ReplaceAll(body.String(), "<table>", `<div class="scroller" tabindex="0" role="region" aria-label="Benchmark table"><table>`)
	html = strings.ReplaceAll(html, "</table>", "</table></div>")
	return template.HTML(html), nil
}

func renderPage(path string, p page) error {
	var output bytes.Buffer
	if err := pages.Execute(&output, p); err != nil {
		return err
	}
	return os.WriteFile(path, output.Bytes(), 0644)
}
