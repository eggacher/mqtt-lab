package main

import (
	"strings"
	"testing"
)

// TestMochiVersionFromBuildInfo 验证启动日志里的 mochi-mqtt 版本来自构建信息，而不是硬编码。
func TestMochiVersionFromBuildInfo(t *testing.T) {
	v := mochiVersion()
	if v == "" {
		t.Fatal("mochiVersion 不应返回空字符串")
	}
	if v == "unknown" {
		t.Fatal("构建信息里应包含 github.com/mochi-mqtt/server/v2 的版本（go test 也会带模块信息）")
	}
	if !strings.HasPrefix(v, "v") {
		t.Fatalf("mochi 版本格式不符: %q", v)
	}
}
