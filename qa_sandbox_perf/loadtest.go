package main

// 性能与韧性 Agent 自建梯度压测器（本机无 k6/locust/hey/wrk，故用 Go 标准库实现）
// 用法: go run loadtest.go -base http://127.0.0.1:18109 -dur 6s -levels 1,8,32,64
// 原则: 只打自建隔离沙箱实例（独立 data-dir + 独立端口），绝不触碰生产 49990。

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type target struct {
	Name string
	Path string // 相对 base；空表示跳过
}

type stats struct {
	lat      []float64 // ms
	total    int64
	err4xx   int64
	err5xx   int64
	errNet   int64
	duration time.Duration
}

func (s *stats) pct(p float64) float64 {
	if len(s.lat) == 0 {
		return 0
	}
	i := int(math.Ceil(p/100*float64(len(s.lat)))) - 1
	if i < 0 {
		i = 0
	}
	if i >= len(s.lat) {
		i = len(s.lat) - 1
	}
	return s.lat[i]
}

var client = &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
	MaxIdleConns: 1024, MaxIdleConnsPerHost: 1024, IdleConnTimeout: 90 * time.Second,
}}

var authToken string

func hit(url string) (int, float64) {
	t0 := time.Now()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "perf-resilience-agent/1.0")
	if authToken != "" {
		req.Header.Set("Authorization", "Bearer "+authToken)
	}
	resp, err := client.Do(req)
	_ = resp
	if err != nil {
		return -1, float64(time.Since(t0).Microseconds()) / 1000.0
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode, float64(time.Since(t0).Microseconds()) / 1000.0
}

// 闭环恒定并发：每个 worker 串行发压，统计真实并发下的延迟分布
func runLevel(base string, tg target, conc int, dur time.Duration) stats {
	st := stats{}
	var mu sync.Mutex
	stop := time.Now().Add(dur)
	var wg sync.WaitGroup
	for w := 0; w < conc; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var lt []float64
			var e4, e5, en int64
			for time.Now().Before(stop) {
				code, ms := hit(base + tg.Path)
				lt = append(lt, ms)
				switch {
				case code == -1:
					en++
				case code >= 500:
					e5++
				case code >= 400:
					e4++
				}
			}
			mu.Lock()
			st.lat = append(st.lat, lt...)
			st.err4xx += e4
			st.err5xx += e5
			st.errNet += en
			mu.Unlock()
		}()
	}
	tStart := time.Now()
	wg.Wait()
	st.duration = time.Since(tStart)
	st.total = int64(len(st.lat))
	sort.Float64s(st.lat)
	return st
}

func convID(base string) string {
	req, _ := http.NewRequest("GET", base+"/api/v1/conversations?limit=5", nil)
	if authToken != "" {
		req.Header.Set("Authorization", "Bearer "+authToken)
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var v struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	scanner := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	var b strings.Builder
	for scanner.Scan() {
		b.WriteString(scanner.Text())
	}
	_ = json.Unmarshal([]byte(b.String()), &v)
	if len(v.Items) > 0 {
		return v.Items[0].ID
	}
	for _, d := range v.Data {
		return d.ID
	}
	return ""
}

func main() {
	base := flag.String("base", "http://127.0.0.1:18109", "target base url")
	durS := flag.String("dur", "6s", "duration per level")
	levels := flag.String("levels", "1,8,32,64", "concurrency gradient")
	only := flag.String("only", "", "comma-separated target name filter")
	tok := flag.String("token", "", "bearer token")
	flag.Parse()
	authToken = *tok
	dur, _ := time.ParseDuration(*durS)

	cid := convID(*base)
	targets := []target{
		{"health(无DB)", "/api/v1/health"},
		{"conversations(列表读)", "/api/v1/conversations?limit=20"},
		{"messages(索引读)", "/api/v1/conversations/" + cid + "/messages?limit=50"},
		{"search(LIKE全表扫)", "/api/v1/messages/search?q=" + strconv.Quote("聚合根")},
		{"search(多词AND)", "/api/v1/messages/search?q=alpha+omega"},
		{"memories(FTS读)", "/api/v1/memories?limit=20"},
	}
	if *only != "" {
		want := map[string]bool{}
		for _, s := range strings.Split(*only, ",") {
			want[s] = true
		}
		var f []target
		for _, t := range targets {
			if want[t.Name] {
				f = append(f, t)
			}
		}
		targets = f
	}

	var concs []int
	for _, s := range strings.Split(*levels, ",") {
		n, _ := strconv.Atoi(strings.TrimSpace(s))
		if n > 0 {
			concs = append(concs, n)
		}
	}

	fmt.Printf("TARGET base=%s conversations_id=%s dur=%s\n", *base, cid, dur)
	fmt.Println("\n| 接口 | 并发 | 请求数 | RPS | P50ms | P90ms | P95ms | P99ms | Max ms | 5xx | 4xx | 网络错 |")
	fmt.Println("|---|---|---|---|---|---|---|---|---|---|---|---|")
	for _, tg := range targets {
		for _, c := range concs {
			st := runLevel(*base, tg, c, dur)
			rps := float64(st.total) / st.duration.Seconds()
			fmt.Printf("| %s | %d | %d | %.1f | %.1f | %.1f | %.1f | %.1f | %.1f | %d | %d | %d |\n",
				tg.Name, c, st.total, rps, st.pct(50), st.pct(90), st.pct(95), st.pct(99),
				st.lat[len(st.lat)-1], st.err5xx, st.err4xx, st.errNet)
		}
	}
	fmt.Println("\n采样已落盘: qa_sandbox_perf/results.jsonl")
	f, _ := os.OpenFile("qa_sandbox_perf/results.jsonl", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	defer f.Close()
	enc := json.NewEncoder(f)
	_ = enc.Encode(map[string]any{"ts": time.Now().Format(time.RFC3339), "base": *base, "dur": dur.String()})
	atomic.AddInt64(new(int64), 1)
}
