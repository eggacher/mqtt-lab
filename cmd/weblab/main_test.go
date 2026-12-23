package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// TestNewHandlerServesStaticFiles 验证 weblab 的静态处理器能返回目录里的文件，
// 并带上 no-store（开发时改 js/css 刷新即生效）。
func TestNewHandlerServesStaticFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>weblab</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	// http.FileServer 把 /index.html 301 到 ./（保留查询参数），根路径直接返回 index.html。
	req := httptest.NewRequest(http.MethodGet, "/index.html?auto=1", nil)
	rec := httptest.NewRecorder()
	newHandler(dir).ServeHTTP(rec, req)
	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("/index.html status = %d，期望 301", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "./?auto=1" {
		t.Fatalf("/index.html Location = %q，期望 ./?auto=1", loc)
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	rec = httptest.NewRecorder()
	newHandler(dir).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d，期望 200", rec.Code)
	}
	if got := rec.Body.String(); got != "<h1>weblab</h1>" {
		t.Fatalf("body = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q，期望 no-store", got)
	}

	// 目录不存在时返回 404（而不是 panic）。
	req = httptest.NewRequest(http.MethodGet, "/missing.html", nil)
	rec = httptest.NewRecorder()
	newHandler(dir).ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("缺失文件 status = %d，期望 404", rec.Code)
	}
}

// TestLocalIPv4AddrsNoLoopback 验证打印出的局域网地址不包含回环/非法地址。
func TestLocalIPv4AddrsNoLoopback(t *testing.T) {
	for _, ip := range localIPv4Addrs() {
		if ip == "127.0.0.1" || ip == "::1" || ip == "" {
			t.Fatalf("localIPv4Addrs 不应返回回环地址: %q", ip)
		}
	}
}
