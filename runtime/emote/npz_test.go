package emote

import (
	"encoding/base64"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// 两个 numpy 写出来的 npz fixture 内容，base64 内联。
//
// 为什么不直接放 .npz 文件：仓库不提交二进制文件（.npz 是 zip，二进制）。
// 把字节内联成 base64 就还是能测「numpy 写的 npz 能不能读」这件事，
// 而且仓库里只剩文本。
//
// 这两个样例是 numpy 生成的极小向量库：
//
//	sample.npz      X float32 3x4、labels int64、centers float32、k=2
//	sample_f64.npz  同内容但 X 是 float64（验证降精度到 float32）
const sampleNPZBase64 = "UEsDBC0AAAAIAAAAIQBLPVTv//////////8FABQAWC5ucHkBABAAsAAAAAAAAABZAAAAAAAAAJvsF+obEMnIUMZQrZ6SWpxcpG6loG6TZqKuo6Cell9UUpSYF59flJIKEndLzClOBYoXZyQWpAL5GsY6CiaaOgq1CmQDLgaGBnsGDIAQS0tLsz975owtjA8AUEsDBC0AAAAIAAAAIQDn8dzB//////////8LABQAY2VudGVycy5ucHkBABAAoAAAAAAAAABQAAAAAAAAAJvsF+obEMnIUMZQrZ6SWpxcpG6loG6TZqKuo6Cell9UUpSYF59flJIKEndLzClOBYoXZyQWpAL5GkY6CiaaOgq1CmQDLgYGBnsoRgMNYDEAUEsDBC0AAAAIAAAAIQCF1vXK//////////8KABQAbGFiZWxzLm5weQEAEACYAAAAAAAAAEkAAAAAAAAAm+wX6hsQychQxlCtnpJanFykbqWgbpNpoa6joJ6WX1RSlJgXn1+UkgoSd0vMKU4FihdnJBakAvkaxjqaOgq1ChQALgY0wAilAVBLAQItAy0AAAAIAAAAIQBLPVTvWQAAALAAAAAFAAAAAAAAAAAAAACAAQAAAABYLm5weVBLAQItAy0AAAAIAAAAIQDn8dzBUAAAAKAAAAALAAAAAAAAAAAAAACAAZAAAABjZW50ZXJzLm5weVBLAQItAy0AAAAIAAAAIQCF1vXKSQAAAJgAAAAKAAAAAAAAAAAAAACAAR0BAABsYWJlbHMubnB5UEsFBgAAAAADAAMApAAAAKIBAAAAAA=="

const sampleF64NPZBase64 = "UEsDBC0AAAAIAAAAIQAQzxJ6//////////8FABQAWC5ucHkBABAA4AAAAAAAAABdAAAAAAAAAJvsF+obEMnIUMZQrZ6SWpxcpG6loG6TZqGuo6Cell9UUpSYF59flJIKEndLzClOBYoXZyQWpAL5GsY6CiaaOgq1CmQDLgYw+GDPQBTAqu7AmTNvQOILZs7ciSEPAFBLAwQtAAAACAAAACEAKqpd1f//////////CwAUAGNlbnRlcnMubnB5AQAQAMAAAAAAAAAAUQAAAAAAAACb7BfqGxDJyFDGUK2eklqcXKRupaBuk2ahrqOgnpZfVFKUmBefX5SSChJ3S8wpTgWKF2ckFqQC+RpGOgommjoKtQpkAy4GMHhgj0oTAh/g6gBQSwMELQAAAAgAAAAhAIXW9cr//////////woAFABsYWJlbHMubnB5AQAQAJgAAAAAAAAASQAAAAAAAACb7BfqGxDJyFDGUK2eklqcXKRupaBuk2mhrqOgnpZfVFKUmBefX5SSChJ3S8wpTgWKF2ckFqQC+RrGOpo6CrUKFAAuBjTACKUBUEsBAi0DLQAAAAgAAAAhABDPEnpdAAAA4AAAAAUAAAAAAAAAAAAAAIABAAAAAFgubnB5UEsBAi0DLQAAAAgAAAAhACqqXdVRAAAAwAAAAAsAAAAAAAAAAAAAAIABlAAAAGNlbnRlcnMubnB5UEsBAi0DLQAAAAgAAAAhAIXW9cpJAAAAmAAAAAoAAAAAAAAAAAAAAIABIgEAAGxhYmVscy5ucHlQSwUGAAAAAAMAAwCkAAAApwEAAAAA"

// writeFixture 把内联的 base64 解码到临时目录，返回文件路径。
func writeFixture(t *testing.T, name, content string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(content)
	if err != nil {
		t.Fatalf("fixture %s 解码失败: %v", name, err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("写 fixture %s 失败: %v", name, err)
	}
	return path
}

// TestReadVecDBFixture decodes a numpy-written npz fixture.
func TestReadVecDBFixture(t *testing.T) {
	path := writeFixture(t, "sample.npz", sampleNPZBase64)
	database, err := readVecDB(path)
	if err != nil {
		t.Fatalf("readVecDB: %v", err)
	}
	if database.Rows != 3 || database.Dim != 4 || database.Clusters != 2 {
		t.Fatalf("shape = %d rows / %d dim / %d clusters, want 3/4/2", database.Rows, database.Dim, database.Clusters)
	}
	want := []float32{1, 0, 0, 0, 0, 1, 0, 0, 0.9, 0.1, 0, 0}
	for i, value := range want {
		if math.Abs(float64(database.X[i]-value)) > 1e-6 {
			t.Fatalf("X[%d] = %v, want %v", i, database.X[i], value)
		}
	}
	if database.Labels[0] != 0 || database.Labels[2] != 1 {
		t.Fatalf("labels = %v, want [0 0 1]", database.Labels)
	}
}

// TestReadVecDBFloat64Narrows verifies float64 storage is narrowed to float32.
func TestReadVecDBFloat64Narrows(t *testing.T) {
	path := writeFixture(t, "sample_f64.npz", sampleF64NPZBase64)
	database, err := readVecDB(path)
	if err != nil {
		t.Fatalf("readVecDB: %v", err)
	}
	if database.Dim != 4 || database.Rows != 3 {
		t.Fatalf("shape = %d/%d, want 3/4", database.Rows, database.Dim)
	}
	want := []float32{1, 0, 0, 0, 0, 1, 0, 0, 0.9, 0.1, 0, 0}
	for i, value := range want {
		if math.Abs(float64(database.X[i]-value)) > 1e-6 {
			t.Fatalf("X[%d] = %v, want %v", i, database.X[i], value)
		}
	}
}

// TestVecDBRoundTrip writes and reads the database back without loss.
func TestVecDBRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), VECTOR_DB_FILE_NAME)
	x := []float32{1, 2, 3, 4}
	centers := []float32{1.5, 2.5, 3.5, 4.5}
	labels := []int64{0, 1}
	if err := writeVecDB(path, x, centers, labels, 2, 2, 2); err != nil {
		t.Fatalf("writeVecDB: %v", err)
	}
	database, err := readVecDB(path)
	if err != nil {
		t.Fatalf("readVecDB: %v", err)
	}
	if database.Rows != 2 || database.Dim != 2 || database.Clusters != 2 {
		t.Fatalf("shape = %d/%d/%d, want 2/2/2", database.Rows, database.Dim, database.Clusters)
	}
	for i := range x {
		if database.X[i] != x[i] {
			t.Fatalf("X[%d] = %v, want %v", i, database.X[i], x[i])
		}
	}
	if database.Labels[0] != 0 || database.Labels[1] != 1 {
		t.Fatalf("labels = %v, want [0 1]", database.Labels)
	}
}

// TestWriteVecDBShapeGuard rejects inconsistent arguments.
func TestWriteVecDBShapeGuard(t *testing.T) {
	err := writeVecDB(filepath.Join(t.TempDir(), VECTOR_DB_FILE_NAME), []float32{1}, []float32{1}, []int64{0}, 2, 1, 1)
	if err == nil {
		t.Fatal("want shape error")
	}
}

// TestReadVecDBCorrupt wraps decode failures in ErrVectorDBCorrupt.
func TestReadVecDBCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.npz")
	if err := os.WriteFile(path, []byte("not a zip"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := readVecDB(path); !errors.Is(err, ErrVectorDBCorrupt) {
		t.Fatalf("err = %v, want ErrVectorDBCorrupt", err)
	}
}

// TestEncodeNpyHeaderAlignment checks the 64-byte aligned header numpy expects.
func TestEncodeNpyHeaderAlignment(t *testing.T) {
	payload := encodeNpy("<f4", []int{2, 2}, make([]byte, 16))
	headerLen := int(payload[8]) | int(payload[9])<<8
	if (10+headerLen)%64 != 0 {
		t.Fatalf("header length %d breaks alignment (total %d)", headerLen, 10+headerLen)
	}
	if got := string(payload[10+headerLen-1]); got != "\n" {
		t.Fatalf("header does not end with newline: %q", got)
	}
	array, err := decodeNpy(payload)
	if err != nil {
		t.Fatalf("decodeNpy: %v", err)
	}
	if len(array.shape) != 2 || array.shape[0] != 2 || array.shape[1] != 2 {
		t.Fatalf("shape = %v, want [2 2]", array.shape)
	}
}
