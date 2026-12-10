// ICO 内嵌 PNG 档的解码测试。
//
// 为什么单列：这条路径原先 0% 覆盖，而它藏着两类真实风险 ——
//  1. `iconPixmap.W/H` 若取目录项声明值而 `Data` 按实际像素算，畸形 ICO 会让
//     下游按 W×H×4 读越界（SNI 消费方就是这么读的）；
//  2. 注释承诺「按面积从小到大排序」，实现里曾经没有 sort。

package tray

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// makePNG 生成一张 w×h 的 PNG，第 i 个像素用 cols[i] 填。
func makePNG(t *testing.T, w, h int, cols []color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i, c := range cols {
		img.SetNRGBA(i%w, i/w, c)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("编码 PNG 失败：%v", err)
	}
	return buf.Bytes()
}

// buildICO 拼一个单档 ICO：目录项声明 dw×dh，实际数据是 blob。
// dw/dh 传 0 表示 256（ICO 惯例）。故意允许声明值与实际不符，用来验自洽性。
func buildICO(dw, dh byte, blob []byte) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, uint16(0)) // reserved
	_ = binary.Write(&b, binary.LittleEndian, uint16(1)) // type = icon
	_ = binary.Write(&b, binary.LittleEndian, uint16(1)) // count
	b.WriteByte(dw)
	b.WriteByte(dh)
	b.WriteByte(0)                                       // colorCount
	b.WriteByte(0)                                       // reserved
	_ = binary.Write(&b, binary.LittleEndian, uint16(1)) // planes
	_ = binary.Write(&b, binary.LittleEndian, uint16(32))
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(blob)))
	_ = binary.Write(&b, binary.LittleEndian, uint32(22)) // 6 + 16
	b.Write(blob)
	return b.Bytes()
}

// TestPNGToARGB32Order PNG 通道顺序必须是 A、R、G、B（SNI 的 IconPixmap 约定），
// 且宽高来自图像自身而不是外部声明。
func TestPNGToARGB32Order(t *testing.T) {
	blob := makePNG(t, 2, 1, []color.NRGBA{
		{R: 255, A: 255},
		{G: 255, A: 255},
	})
	data, w, h, err := pngToARGB32(blob)
	if err != nil {
		t.Fatalf("解 PNG 失败：%v", err)
	}
	if w != 2 || h != 1 {
		t.Fatalf("尺寸应为 2x1，实得 %dx%d", w, h)
	}
	if len(data) != w*h*4 {
		t.Fatalf("数据长度应为 W×H×4=%d，实得 %d", w*h*4, len(data))
	}
	want := []byte{
		255, 255, 0, 0, // 像素0：A=255 R=255 G=0 B=0
		255, 0, 255, 0, // 像素1：A=255 R=0 G=255 B=0
	}
	for i := range want {
		if data[i] != want[i] {
			t.Fatalf("ARGB 字节序不符\n实得：%v\n要：  %v", data, want)
		}
	}
}

// TestPNGToARGB32RejectsBadData 非 PNG 数据要报错而不是返回空像素。
func TestPNGToARGB32RejectsBadData(t *testing.T) {
	if _, _, _, err := pngToARGB32([]byte("not a png")); err == nil {
		t.Error("非 PNG 数据应报错")
	}
}

// TestDecodeIconTrustsImageHeader 目录项声明 64×64、PNG 实际 2×1 时必须采信 2×1 ——
// 否则 W×H×4 与 len(Data) 不等，下游按声明尺寸读就越界。
func TestDecodeIconTrustsImageHeader(t *testing.T) {
	pix := makePNG(t, 2, 1, []color.NRGBA{{R: 255, A: 255}, {G: 255, A: 255}})
	ico := buildICO(64, 64, pix) // 目录项撒谎

	out, err := decodeIcon(ico)
	if err != nil {
		t.Fatalf("解码失败：%v", err)
	}
	if len(out) != 1 {
		t.Fatalf("应有 1 档，实得 %d", len(out))
	}
	got := out[0]
	if got.W != 2 || got.H != 1 {
		t.Errorf("宽高应采信图像头 2x1，实得 %dx%d（目录项声明 64x64）", got.W, got.H)
	}
	if int(got.W)*int(got.H)*4 != len(got.Data) {
		t.Errorf("W×H×4 必须等于 len(Data)：%d×%d×4=%d，实际 %d",
			got.W, got.H, int(got.W)*int(got.H)*4, len(got.Data))
	}
}

// TestDecodeIconSortsByArea 多档必须按面积升序返回（注释的承诺，实现要兑现）。
func TestDecodeIconSortsByArea(t *testing.T) {
	small := makePNG(t, 1, 1, []color.NRGBA{{A: 255}})
	big := makePNG(t, 4, 4, nil) // 全透明 4x4

	// 手工拼两档，故意把大档放前面
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, uint16(0))
	_ = binary.Write(&b, binary.LittleEndian, uint16(1))
	_ = binary.Write(&b, binary.LittleEndian, uint16(2))
	offset := 6 + 2*16
	for _, entry := range []struct {
		dw, dh byte
		blob   []byte
	}{{4, 4, big}, {1, 1, small}} {
		b.WriteByte(entry.dw)
		b.WriteByte(entry.dh)
		b.WriteByte(0)
		b.WriteByte(0)
		_ = binary.Write(&b, binary.LittleEndian, uint16(1))
		_ = binary.Write(&b, binary.LittleEndian, uint16(32))
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(entry.blob)))
		_ = binary.Write(&b, binary.LittleEndian, uint32(offset))
		offset += len(entry.blob)
	}
	b.Write(big)
	b.Write(small)

	out, err := decodeIcon(b.Bytes())
	if err != nil {
		t.Fatalf("解码失败：%v", err)
	}
	if len(out) != 2 {
		t.Fatalf("应有 2 档，实得 %d", len(out))
	}
	if out[0].W*out[0].H > out[1].W*out[1].H {
		t.Errorf("应按面积升序，实得 %dx%d 在前、%dx%d 在后",
			out[0].W, out[0].H, out[1].W, out[1].H)
	}
}
