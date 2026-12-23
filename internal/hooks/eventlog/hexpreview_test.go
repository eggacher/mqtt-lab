package eventlog

import (
	"bytes"
	"strings"
	"testing"
)

// TestHexPreviewTruncationTotal 验证截断提示里的"共 N 字节"用的是原始长度，
// 而不是截断后的预览长度（100KB payload 不能显示"共 16 字节"）。
func TestHexPreviewTruncationTotal(t *testing.T) {
	payload := bytes.Repeat([]byte("A"), 100*1024) // 102400 字节
	got := hexPreview(payload, defaultPayloadPreview)

	wantPrefix := "41 41 41 41 41 41 41 41 41 41 41 41 41 41 41 41"
	if !strings.HasPrefix(got, wantPrefix) {
		t.Fatalf("预览前 16 字节不对: %q", got)
	}
	if !strings.Contains(got, "...(共 102400 字节)") {
		t.Fatalf("截断提示应显示原始总长度 102400 字节，实际: %q", got)
	}
	if strings.Contains(got, "共 16 字节") {
		t.Fatalf("截断提示错误地使用了截断后的长度: %q", got)
	}
	// 预览部分只能有 16 个字节（32 个十六进制字符 + 15 个空格）
	previewPart := strings.SplitN(got, "...", 2)[0]
	if n := len(strings.Fields(previewPart)); n != 16 {
		t.Fatalf("预览字节数 = %d，期望 16", n)
	}

	// trace 模式预览更长，但总数依旧正确
	gotTrace := hexPreview(payload, tracePayloadPreview)
	if !strings.Contains(gotTrace, "...(共 102400 字节)") {
		t.Fatalf("trace 截断提示总长度不对: %q", gotTrace)
	}
	if n := len(strings.Fields(strings.SplitN(gotTrace, "...", 2)[0])); n != 64 {
		t.Fatalf("trace 预览字节数 = %d，期望 64", n)
	}
}

func TestHexPreviewBoundaries(t *testing.T) {
	// 空 payload
	if got := hexPreview(nil, 16); got != `""` {
		t.Fatalf("空 payload 应返回 \"\"，得到 %q", got)
	}
	// 不超过上限：完整打印，不带省略号
	exact := bytes.Repeat([]byte{0xAB}, 16)
	got := hexPreview(exact, 16)
	if strings.Contains(got, "...") {
		t.Fatalf("恰好等于上限不应截断: %q", got)
	}
	if len(strings.Fields(got)) != 16 {
		t.Fatalf("恰好 16 字节应完整打印: %q", got)
	}
	// 超过上限 1 字节：截断且总数为 17
	got = hexPreview(bytes.Repeat([]byte{0xAB}, 17), 16)
	if !strings.HasSuffix(got, "...(共 17 字节)") {
		t.Fatalf("超 1 字节时总长度应为 17: %q", got)
	}
	// trace 模式下的短 payload 完整打印
	short := []byte("hello")
	if got := hexPreview(short, tracePayloadPreview); got != "68 65 6c 6c 6f" {
		t.Fatalf("短 payload 预览不符: %q", got)
	}
}
