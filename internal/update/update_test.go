package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"testing"
)

func TestIsNewer(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		// 常规比较
		{"v0.1.3", "v0.1.2", true},
		{"v0.2.0", "v0.1.9", true},
		{"v1.0.0", "v0.9.9", true},
		{"v0.1.2", "v0.1.3", false},
		{"v0.1.2", "v0.1.2", false},
		// current 是 tag 后又有本地提交（git describe）：按同版本处理，不提示
		{"v0.1.3", "v0.1.3-4-gabcdef", false},
		{"v0.1.4", "v0.1.3-4-gabcdef", true},
		// 无 v 前缀（发版 tag 都带 v，但比较不应依赖前缀）
		{"0.1.3", "v0.1.2", true},
		// dev / 裸 hash 本地构建：解析不出 x.y.z，不提示
		{"v0.1.3", "dev", false},
		{"v0.1.3", "4d5b114", false},
		// latest 解析不出：不提示
		{"latest", "v0.1.2", false},
	}
	for _, c := range cases {
		if got := isNewer(c.latest, c.current); got != c.want {
			t.Errorf("isNewer(%q, %q) = %v, want %v", c.latest, c.current, got, c.want)
		}
	}
}

func TestChecksumFor(t *testing.T) {
	sums := []byte("abc0def0  termote_v0.1.3_darwin_amd64.tar.gz\n" +
		"0123abcd  termote_v0.1.3_darwin_arm64.tar.gz\n")
	got, ok := checksumFor(sums, "termote_v0.1.3_darwin_arm64.tar.gz")
	if !ok || got != "0123abcd" {
		t.Fatalf("checksumFor = %q, %v", got, ok)
	}
	if _, ok := checksumFor(sums, "termote_v0.1.4_darwin_arm64.tar.gz"); ok {
		t.Fatal("不存在的资产不应命中")
	}
}

// 打一个仿发版格式的 tar.gz：顶层目录 termote_v0.1.3_darwin_arm64/ 下
// 放 termote 二进制与 README。
func fakeArchive(t *testing.T, top string, bin []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tr := tar.NewWriter(gz)
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []struct {
		name    string
		typ     byte
		content []byte
	}{
		{top + "/", tar.TypeDir, nil},
		{top + "/README.md", tar.TypeReg, []byte("readme")},
		{top + "/termote", tar.TypeReg, bin},
	} {
		hdr := &tar.Header{Name: e.name, Mode: 0o755, Size: int64(len(e.content)), Typeflag: e.typ}
		must(tr.WriteHeader(hdr))
		if len(e.content) > 0 {
			_, werr := tr.Write(e.content)
			must(werr)
		}
	}
	must(tr.Close())
	must(gz.Close())
	return buf.Bytes()
}

func TestExtractBinary(t *testing.T) {
	bin := []byte("pretend this is a macho binary, much longer than a header")
	data := fakeArchive(t, "termote_v0.1.3_darwin_arm64", bin)
	got, err := extractBinary(data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, bin) {
		t.Fatalf("解出的二进制不一致：%d bytes vs %d bytes", len(got), len(bin))
	}
}

func TestExtractBinaryNotARchive(t *testing.T) {
	if _, err := extractBinary([]byte("not a tarball")); err == nil {
		t.Fatal("坏压缩包应报错")
	}
}

// extractBinary 找不到 termote 条目时应报错（如发版目录命名变化）。
func TestExtractBinaryMissing(t *testing.T) {
	// 只含 README、没有 termote 条目的压缩包。
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tr := tar.NewWriter(gz)
	if err := tr.WriteHeader(&tar.Header{Name: "pkg/README.md", Mode: 0o644, Size: 6, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Write([]byte("readme")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []io.Closer{tr, gz} {
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := extractBinary(buf.Bytes()); err == nil {
		t.Fatal("缺二进制的压缩包应报错")
	}
}
