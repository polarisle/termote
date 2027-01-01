package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Apply 下载最新 release 的当前架构压缩包，sha256 校验后解出二进制，
// 原子替换当前可执行文件。成功返回 release（tag 即新版本号），
// 由调用方负责重启进程。更新不接收调用方上下文：页面中途关掉也应完成；
// 下载与解包整体限时 3 分钟。
func Apply(log *slog.Logger) (*Release, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	rel, err := fetchLatest(ctx)
	if err != nil {
		return nil, fmt.Errorf("检查最新版本失败: %w", err)
	}
	// Release 资产名与发版 workflow 的打包规则对齐：
	// termote_<tag>_darwin_<arch>.tar.gz（包内顶层目录同名，二进制为 termote）。
	asset := fmt.Sprintf("termote_%s_darwin_%s.tar.gz", rel.Tag, runtime.GOARCH)
	assetURL, ok := rel.Assets[asset]
	if !ok {
		return nil, fmt.Errorf("release %s 缺少当前架构资产 %s", rel.Tag, asset)
	}
	data, err := download(ctx, assetURL)
	if err != nil {
		return nil, fmt.Errorf("下载 %s 失败: %w", asset, err)
	}

	// sha256 校验：checksums.txt 由发版 workflow 一并上传，有则强校验，
	// 无则跳过（只在资产缺席时，正常 release 都有）。
	if sumURL, ok := rel.Assets["checksums.txt"]; ok {
		sums, err := download(ctx, sumURL)
		if err != nil {
			return nil, fmt.Errorf("下载 checksums.txt 失败: %w", err)
		}
		want, ok := checksumFor(sums, asset)
		if !ok {
			return nil, fmt.Errorf("checksums.txt 缺少 %s 的条目", asset)
		}
		got := sha256.Sum256(data)
		if hex.EncodeToString(got[:]) != want {
			return nil, fmt.Errorf("sha256 校验失败: %s", asset)
		}
	} else {
		log.Warn("release 缺少 checksums.txt，跳过 sha256 校验", "tag", rel.Tag)
	}

	bin, err := extractBinary(data)
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	exe, _ = filepath.EvalSymlinks(exe)
	// 写到同目录临时文件后 rename：同卷原子替换，正在运行的二进制也可安全覆盖。
	tmp := exe + ".new"
	if err := writeExecutable(tmp, bin); err != nil {
		_ = os.Remove(tmp)
		return nil, fmt.Errorf("写入 %s 失败: %w", tmp, err)
	}
	if err := os.Rename(tmp, exe); err != nil {
		_ = os.Remove(tmp)
		return nil, fmt.Errorf("替换 %s 失败: %w", exe, err)
	}
	log.Info("新版本已就位", "tag", rel.Tag, "exe", exe)
	return rel, nil
}

// download 拉取一个完整资产到内存（单二进制压缩包约十几 MB）。
func download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "termote")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 256<<20))
}

// checksumFor 从 sha256sum 生成的 checksums.txt 内容里找资产的哈希。
// 行格式："<hex>  <文件名>"（sha256sum 两个空格分隔）。
func checksumFor(sums []byte, asset string) (string, bool) {
	for _, line := range strings.Split(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == asset {
			return f[0], true
		}
	}
	return "", false
}

// extractBinary 从 release 压缩包解出 termote 二进制（tar.gz，二进制
// 位于顶层目录 termote_<tag>_darwin_<arch>/termote 下）。
func extractBinary(data []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("解压 %s 失败: %w", "gzip", err)
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("压缩包里没有 termote 二进制")
		}
		if err != nil {
			return nil, fmt.Errorf("读取压缩包失败: %w", err)
		}
		if hdr.Typeflag == tar.TypeReg && filepath.Base(hdr.Name) == "termote" {
			return io.ReadAll(io.LimitReader(tr, 128<<20))
		}
	}
}

// writeExecutable 写二进制并赋可执行权限。
func writeExecutable(path string, bin []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := f.Write(bin); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
