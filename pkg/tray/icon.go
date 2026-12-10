// 图标解码：ICO → ARGB32（平台无关）。
//
// 为什么放在无 build tag 的文件里：解码是纯字节运算，不碰任何平台 API ——
// 放在这里 Windows / Linux / macOS 都能编译与单测。Linux 的 SNI 需要 ARGB32，
// 而 Windows 走 Win32 HICON 路径不用它，但测试覆盖率比「只在一个平台可见」值钱。

package tray

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image/png"
	"sort"
)

// iconPixmap SNI 的 IconPixmap 条目：宽、高、ARGB32 像素（网络字节序）。
//
// 签名是 `(iiay)` —— godbus 按字段顺序推断，别改字段名或顺序。
// 像素排布：每像素 4 字节 A、R、G、B（大端，即高位在前），逐行从上到下。
type iconPixmap struct {
	W    int32
	H    int32
	Data []byte
}

// decodeIcon 把调用方给的 .ico 字节解成 SNI 可用的 ARGB32 像素组。
//
// 为什么自己解：Options.Icon 的契约是 .ico（Windows 原生格式），而 SNI 要的是
// ARGB32 数组。Go 标准库没有 ICO / BMP 解码器（image/bmp 在 x/image 里），
// 引 x/image 只为解一张图标不划算 —— ICO 内的 DIB 结构固定，手写约 60 行。
//
// 支持两种内嵌格式：
//   - PNG（Vista 起的大图标常用）：标准库 image/png 直接解
//   - BMP/DIB（32bpp 未压缩）：手写解，像素自下而上、BGRA 排列
//
// 返回按面积从小到大排序的像素组：桌面环境通常自选最接近 22×22 的一档，
// 全给出去比自己挑更稳（契约 §4 图标行）。
func decodeIcon(ico []byte) ([]iconPixmap, error) {
	if len(ico) < 6 {
		return nil, errors.New("ico: 数据太短")
	}
	if binary.LittleEndian.Uint16(ico[0:2]) != 0 || binary.LittleEndian.Uint16(ico[2:4]) != 1 {
		return nil, errors.New("ico: 不是 ICO 文件（reserved/type 不符）")
	}
	count := int(binary.LittleEndian.Uint16(ico[4:6]))
	if count == 0 || count > 64 {
		return nil, fmt.Errorf("ico: 图像数 %d 不合理", count)
	}
	if len(ico) < 6+count*16 {
		return nil, errors.New("ico: 目录项被截断")
	}

	out := make([]iconPixmap, 0, count)
	for i := 0; i < count; i++ {
		off := 6 + i*16
		size := int(binary.LittleEndian.Uint32(ico[off+8 : off+12]))
		imgOff := int(binary.LittleEndian.Uint32(ico[off+12 : off+16]))
		if size <= 0 || imgOff < 0 || imgOff+size > len(ico) {
			continue // 单档损坏不毁整份：能用的档位照给
		}
		blob := ico[imgOff : imgOff+size]

		// 宽高由图像自身头给出（不取目录项），保证 W×H×4 == len(Data)。
		var data []byte
		var aw, ah int
		var err error
		if bytes.HasPrefix(blob, []byte("\x89PNG\r\n\x1a\n")) {
			data, aw, ah, err = pngToARGB32(blob)
		} else {
			data, aw, ah, err = dibToARGB32(blob)
		}
		if err != nil {
			continue
		}
		out = append(out, iconPixmap{W: int32(aw), H: int32(ah), Data: data})
	}
	if len(out) == 0 {
		return nil, errors.New("ico: 没有任何一档能解码")
	}
	// 兑现上面注释的承诺：按面积从小到大，让调用方自选时不必再排。
	sort.Slice(out, func(i, j int) bool {
		return out[i].W*out[i].H < out[j].W*out[j].H
	})
	return out, nil
}

// pngToARGB32 解 ICO 内嵌的 PNG 档，返回像素与**图像自身的真实宽高**。
//
// ★ 不接收目录项声明的宽高：`iconPixmap.W/H` 必须与 `len(Data)/4` 严格自洽，
// 否则下游按 W×H×4 读会越界或错位。目录项是外部声明、可被伪造，图像头才是真相。
func pngToARGB32(blob []byte) ([]byte, int, int, error) {
	img, err := png.Decode(bytes.NewReader(blob))
	if err != nil {
		return nil, 0, 0, err
	}
	b := img.Bounds()
	bw, bh := b.Dx(), b.Dy()
	if bw <= 0 || bh <= 0 {
		return nil, 0, 0, errors.New("png: 空图")
	}
	out := make([]byte, bw*bh*4)
	for y := 0; y < bh; y++ {
		for x := 0; x < bw; x++ {
			r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			o := (y*bw + x) * 4
			// RGBA() 返回 16 位预乘值 ⇒ 右移 8 位取高字节
			out[o] = byte(a >> 8)
			out[o+1] = byte(r >> 8)
			out[o+2] = byte(g >> 8)
			out[o+3] = byte(bl >> 8)
		}
	}
	return out, bw, bh, nil
}

// dibToARGB32 解 ICO 内嵌的 BMP/DIB 档，返回像素与**图像自身的真实宽高**。
//
// ICO 里的 DIB 与独立 .bmp 有两处不同，都是经典坑：
//  1. 没有 BITMAPFILEHEADER（直接以 BITMAPINFOHEADER 开头）
//  2. biHeight 是**实际高度的两倍** —— 多出来的一半是 AND 掩码区
//
// 像素自下而上存储（bottom-up），每像素 BGRA。32bpp 下 alpha 通道有效；
// 若整幅 alpha 全 0（老式图标只给 AND 掩码），按不透明处理，免得整个图标消失。
//
// ★ 尺寸以 DIB 头为准，不再用目录项裁切：目录项与像素数据不一致的畸形档，
// 若按目录值上报会让 `W×H×4 ≠ len(Data)`，下游按声明尺寸读就越界。
func dibToARGB32(blob []byte) ([]byte, int, int, error) {
	const headerSize = 40
	if len(blob) < headerSize {
		return nil, 0, 0, errors.New("dib: 头部被截断")
	}
	biSize := int(binary.LittleEndian.Uint32(blob[0:4]))
	if biSize < headerSize || biSize > len(blob) {
		return nil, 0, 0, fmt.Errorf("dib: biSize=%d 不合理", biSize)
	}
	biWidth := int(int32(binary.LittleEndian.Uint32(blob[4:8])))
	biHeight := int(int32(binary.LittleEndian.Uint32(blob[8:12])))
	biBitCount := binary.LittleEndian.Uint16(blob[14:16])
	biCompression := binary.LittleEndian.Uint32(blob[16:20])

	if biBitCount != 32 || biCompression != 0 {
		return nil, 0, 0, fmt.Errorf("dib: 只支持 32bpp 未压缩，实际 %dbpp/compression=%d", biBitCount, biCompression)
	}
	realH := biHeight / 2
	if realH <= 0 || biWidth <= 0 {
		return nil, 0, 0, fmt.Errorf("dib: 尺寸非法 %dx%d", biWidth, biHeight)
	}
	cw, ch := biWidth, realH

	rowSize := biWidth * 4
	pixStart := biSize
	if pixStart+rowSize*realH > len(blob) {
		return nil, 0, 0, errors.New("dib: 像素数据被截断")
	}

	out := make([]byte, cw*ch*4)
	allZeroAlpha := true
	for y := 0; y < ch; y++ {
		srcRow := pixStart + (realH-1-y)*rowSize // bottom-up
		for x := 0; x < cw; x++ {
			p := srcRow + x*4
			bb, gg, rr, aa := blob[p], blob[p+1], blob[p+2], blob[p+3]
			if aa != 0 {
				allZeroAlpha = false
			}
			o := (y*cw + x) * 4
			out[o] = aa
			out[o+1] = rr
			out[o+2] = gg
			out[o+3] = bb
		}
	}
	if allZeroAlpha {
		for i := 0; i < len(out); i += 4 {
			out[i] = 0xFF
		}
	}
	return out, cw, ch, nil
}
