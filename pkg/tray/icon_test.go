package tray

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"
)

// buildTestICO 手工拼一个 2×2、32bpp 的 ICO，像素布局已知，用来钉死
// 「bottom-up 行序 + BGRA → ARGB32」这两个最容易写反的地方。
//
// 期望图像（左上角为原点）：
//
//	(0,0)=红  (1,0)=绿
//	(0,1)=蓝  (1,1)=白
func buildTestICO() []byte {
	const (
		w, h    = 2, 2
		dibSize = 40 + w*h*4 + 8 // header + 像素 + AND mask（2 行 × 4 字节对齐）
	)
	buf := new(bytes.Buffer)

	// ICONDIR
	_ = binary.Write(buf, binary.LittleEndian, uint16(0)) // reserved
	_ = binary.Write(buf, binary.LittleEndian, uint16(1)) // type=icon
	_ = binary.Write(buf, binary.LittleEndian, uint16(1)) // count

	// ICONDIRENTRY（16 字节）
	buf.WriteByte(w)
	buf.WriteByte(h)
	buf.WriteByte(0)                                       // 调色板数
	buf.WriteByte(0)                                       // reserved
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))  // planes
	_ = binary.Write(buf, binary.LittleEndian, uint16(32)) // bitcount
	_ = binary.Write(buf, binary.LittleEndian, uint32(dibSize))
	_ = binary.Write(buf, binary.LittleEndian, uint32(6+16)) // offset

	// BITMAPINFOHEADER
	_ = binary.Write(buf, binary.LittleEndian, uint32(40))    // biSize
	_ = binary.Write(buf, binary.LittleEndian, int32(w))      // biWidth
	_ = binary.Write(buf, binary.LittleEndian, int32(h*2))    // biHeight = 2×（含 AND mask）
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))     // biPlanes
	_ = binary.Write(buf, binary.LittleEndian, uint16(32))    // biBitCount
	_ = binary.Write(buf, binary.LittleEndian, uint32(0))     // biCompression
	_ = binary.Write(buf, binary.LittleEndian, uint32(w*h*4)) // biSizeImage
	_ = binary.Write(buf, binary.LittleEndian, int32(0))      // 其余字段补零
	_ = binary.Write(buf, binary.LittleEndian, int32(0))      //
	_ = binary.Write(buf, binary.LittleEndian, uint32(0))     //
	_ = binary.Write(buf, binary.LittleEndian, uint32(0))     //

	// 像素：自下而上。先写 y=1 那行（蓝、白），再写 y=0 那行（红、绿）
	buf.Write([]byte{
		0xFF, 0x00, 0x00, 0xFF, // 蓝 B,G,R,A
		0xFF, 0xFF, 0xFF, 0xFF, // 白
		0x00, 0x00, 0xFF, 0xFF, // 红
		0x00, 0xFF, 0x00, 0xFF, // 绿
	})
	// AND mask：全 0 = 不透明（2 行 × 4 字节对齐）
	buf.Write(make([]byte, 8))
	return buf.Bytes()
}

func TestDecodeIconPixels(t *testing.T) {
	pix, err := decodeIcon(buildTestICO())
	if err != nil {
		t.Fatalf("解码失败：%v", err)
	}
	if len(pix) != 1 {
		t.Fatalf("应解出 1 档，实得 %d", len(pix))
	}
	p := pix[0]
	if p.W != 2 || p.H != 2 {
		t.Fatalf("尺寸 = %dx%d，应为 2x2", p.W, p.H)
	}
	if len(p.Data) != 2*2*4 {
		t.Fatalf("像素字节数 = %d，应为 16", len(p.Data))
	}

	// 期望 ARGB32（A,R,G,B）
	want := [][4]byte{
		{0xFF, 0xFF, 0x00, 0x00}, // (0,0) 红
		{0xFF, 0x00, 0xFF, 0x00}, // (1,0) 绿
		{0xFF, 0x00, 0x00, 0xFF}, // (0,1) 蓝
		{0xFF, 0xFF, 0xFF, 0xFF}, // (1,1) 白
	}
	for i, w := range want {
		got := p.Data[i*4 : i*4+4]
		if !bytes.Equal(got, w[:]) {
			t.Errorf("像素 %d = % X，应为 % X（bottom-up 行序或 BGRA 顺序写反了？）", i, got, w)
		}
	}
}

func TestDecodeIconRealFile(t *testing.T) {
	b, err := os.ReadFile("testdata/tray.ico")
	if err != nil {
		t.Skipf("没有测试图标（%v）", err)
	}
	pix, err := decodeIcon(b)
	if err != nil {
		t.Fatalf("真实 ico 解码失败：%v", err)
	}
	if len(pix) < 3 {
		t.Fatalf("应至少 3 档（16/32/48），实得 %d", len(pix))
	}
	sizes := map[int32]bool{}
	for _, p := range pix {
		sizes[p.W] = true
		if len(p.Data) != int(p.W)*int(p.H)*4 {
			t.Errorf("%dx%d 的像素字节数 = %d，应为 %d", p.W, p.H, len(p.Data), p.W*p.H*4)
		}
		// 真实图标不能全透明（全 0 说明 alpha 通道没读到）
		nonZeroAlpha := false
		for i := 0; i < len(p.Data); i += 4 {
			if p.Data[i] != 0 {
				nonZeroAlpha = true
				break
			}
		}
		if !nonZeroAlpha {
			t.Errorf("%dx%d 整幅 alpha 全 0", p.W, p.H)
		}
	}
	for _, want := range []int32{16, 32, 48} {
		if !sizes[want] {
			t.Errorf("缺 %d×%d 档", want, want)
		}
	}
}

func TestDecodeIconRejects(t *testing.T) {
	cases := map[string][]byte{
		"太短":     {0, 0},
		"不是 ICO": {1, 2, 3, 4, 5, 6},
		"图像数为零":  {0, 0, 1, 0, 0, 0},
		"目录项被截断": {0, 0, 1, 0, 4, 0, 1},
	}
	for name, b := range cases {
		if _, err := decodeIcon(b); err == nil {
			t.Errorf("%s：应当报错，实际通过", name)
		}
	}
}

// TestDecodeIconZeroAlphaOpaque 钉住「老式图标 alpha 全 0 时按不透明处理」——
// 否则整幅图标会变成全透明，在托盘上等于消失。
func TestDecodeIconZeroAlphaOpaque(t *testing.T) {
	ico := buildTestICO()
	// 把四个像素的 alpha 字节（每像素第 4 字节）清 0
	pixOff := 6 + 16 + 40
	for i := 0; i < 4; i++ {
		ico[pixOff+i*4+3] = 0
	}
	pix, err := decodeIcon(ico)
	if err != nil {
		t.Fatalf("解码失败：%v", err)
	}
	for i := 0; i < len(pix[0].Data); i += 4 {
		if pix[0].Data[i] != 0xFF {
			t.Fatalf("alpha 应被补成 0xFF，实际 %#x", pix[0].Data[i])
		}
	}
}
