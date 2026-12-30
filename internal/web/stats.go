package web

import (
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// isBot spots crawlers and link previews by their user agent. It is a
// courtesy filter for the counters, not a security boundary.
func isBot(ua string) bool {
	if ua == "" {
		return true
	}
	l := strings.ToLower(ua)
	for _, n := range []string{"bot", "crawl", "spider", "slurp", "preview", "facebookexternalhit", "whatsapp", "telegram",
		"skypeuripreview", "curl/", "wget/", "python-", "go-http-client", "httpclient", "okhttp", "headlesschrome/1"} {
		if strings.Contains(l, n) {
			return true
		}
	}
	return false
}

// count adds to a cookieless daily counter; failures are only logged.
func (s *Server) count(r *http.Request, key string) {
	if isBot(r.UserAgent()) && !strings.HasPrefix(key, "bot:") {
		key = "bot:" + key
	}
	if err := s.store.Count(r.Context(), key); err != nil {
		s.log.Error("count", "err", err)
	}
}

// countView counts a page view, and the referring site when it is another one.
func (s *Server) countView(r *http.Request, page, lang string, full bool) {
	tier := "public"
	if full {
		tier = "full"
	}
	s.count(r, "view:"+tier+":"+page+":"+lang)
	if ref := r.Referer(); ref != "" && (page == "card" || page == "cv") {
		if u, err := url.Parse(ref); err == nil && u.Hostname() != "" && u.Hostname() != s.cfg.BaseURL.Hostname() {
			prefix := "ref:"
			if isBot(r.UserAgent()) {
				prefix = "bot:ref:"
			}
			if err := s.store.CountSite(r.Context(), prefix, strings.TrimPrefix(u.Hostname(), "www.")); err != nil {
				s.log.Error("count", "err", err)
			}
		}
	}
}

type statRow struct {
	Label string
	N     int
	Pct   int // of the largest row, for bars
}

type statsPage struct {
	Days                    int
	Chart                   template.HTML
	Total, Full, Bots       int
	Pages, Langs, Referrers []statRow
	Funnel                  []statRow
	Activity                []activityRow
}

type activityRow struct {
	When, Label, What, Place string
	PassID                   int64
}

func rows(m map[string]int, limit int) []statRow {
	var out []statRow
	max := 0
	for k, n := range m {
		out = append(out, statRow{Label: k, N: n})
		if n > max {
			max = n
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].N != out[j].N {
			return out[i].N > out[j].N
		}
		return out[i].Label < out[j].Label
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	for i := range out {
		if max > 0 {
			out[i].Pct = out[i].N * 100 / max
		}
	}
	return out
}

func (s *Server) ownerStats(w http.ResponseWriter, r *http.Request) {
	const days = 30
	counts, err := s.store.Counts(r.Context(), days)
	if err != nil {
		s.fail(w, err)
		return
	}
	page := statsPage{Days: days}
	perDay := map[string][2]int{} // public, full
	pages, langs, refs, funnel := map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	for _, c := range counts {
		parts := strings.Split(c.Key, ":")
		switch {
		case parts[0] == "bot":
			page.Bots += c.N
		case parts[0] == "view" && len(parts) == 4:
			d := perDay[c.Day]
			if parts[1] == "full" {
				d[1] += c.N
				page.Full += c.N
			} else {
				d[0] += c.N
			}
			perDay[c.Day] = d
			page.Total += c.N
			pages[parts[2]] += c.N
			langs[parts[3]] += c.N
			if parts[2] == "request" {
				funnel["1 Request form opened"] += c.N
			}
		case parts[0] == "ref":
			refs[strings.TrimPrefix(c.Key, "ref:")] += c.N
		case c.Key == "request:sent":
			funnel["2 Request sent"] += c.N
		case c.Key == "request:confirmed":
			funnel["3 Email confirmed"] += c.N
		case c.Key == "request:approved":
			funnel["4 Approved"] += c.N
		}
	}
	page.Pages, page.Langs, page.Referrers = rows(pages, 0), rows(langs, 0), rows(refs, 10)
	for _, k := range []string{"1 Request form opened", "2 Request sent", "3 Email confirmed", "4 Approved"} {
		page.Funnel = append(page.Funnel, statRow{Label: k[2:], N: funnel[k]})
	}
	page.Chart = dayChart(s.store.Now().UTC(), days, perDay)
	events, err := s.store.Activity(r.Context(), 40)
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, e := range events {
		page.Activity = append(page.Activity, activityRow{When: ago(s.store.Now(), e.At), Label: e.Label, What: describeEvent(e), Place: e.Place, PassID: e.PassID})
	}
	s.renderOwner(w, r, http.StatusOK, "owner_stats", "Stats", page)
}

// dayChart draws daily views as stacked bars (public, Full) in plain SVG.
func dayChart(today time.Time, days int, perDay map[string][2]int) template.HTML {
	const w, h, gap = 300, 80, 2
	bw := float64(w)/float64(days) - gap
	max := 1
	for _, d := range perDay {
		if d[0]+d[1] > max {
			max = d[0] + d[1]
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="chart" viewBox="0 0 %d %d" role="img" aria-label="Views per day, last %d days">`, w, h+12, days)
	for i := 0; i < days; i++ {
		day := today.AddDate(0, 0, i-days+1)
		d := perDay[day.Format("2006-01-02")]
		x := float64(i) * (bw + gap)
		pub := float64(d[0]) / float64(max) * h
		full := float64(d[1]) / float64(max) * h
		fmt.Fprintf(&b, `<g><title>%s: %d public, %d Full</title>`, day.Format("Mon 2 Jan"), d[0], d[1])
		fmt.Fprintf(&b, `<rect class="pub" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/>`, x, h-pub-full, bw, pub)
		fmt.Fprintf(&b, `<rect class="full" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/>`, x, h-full, bw, full)
		if d[0]+d[1] == 0 {
			fmt.Fprintf(&b, `<rect class="zero" x="%.1f" y="%d" width="%.1f" height="1"/>`, x, h-1, bw)
		}
		b.WriteString(`</g>`)
	}
	fmt.Fprintf(&b, `<text x="0" y="%d">%s</text><text x="%d" y="%d" text-anchor="end">today · max %d</text></svg>`,
		h+11, today.AddDate(0, 0, -days+1).Format("2 Jan"), w, h+11, max)
	return template.HTML(b.String())
}
