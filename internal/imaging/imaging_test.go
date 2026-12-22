package imaging_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/gvenusleo/atlas/internal/imaging"
)

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// buildJPEGWithEXIFOrientation 生成携带标准 APP1 EXIF Orientation 标签的真实 JPEG。
func buildJPEGWithEXIFOrientation(t *testing.T, img image.Image, orientation uint16) []byte {
	t.Helper()
	var raw bytes.Buffer
	if err := jpeg.Encode(&raw, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	jpegBytes := raw.Bytes()

	var tiff bytes.Buffer
	tiff.WriteString("MM")
	_ = binary.Write(&tiff, binary.BigEndian, uint16(42))
	_ = binary.Write(&tiff, binary.BigEndian, uint32(8))
	_ = binary.Write(&tiff, binary.BigEndian, uint16(1))
	_ = binary.Write(&tiff, binary.BigEndian, uint16(0x0112))
	_ = binary.Write(&tiff, binary.BigEndian, uint16(3))
	_ = binary.Write(&tiff, binary.BigEndian, uint32(1))
	_ = binary.Write(&tiff, binary.BigEndian, orientation)
	_ = binary.Write(&tiff, binary.BigEndian, uint16(0))
	_ = binary.Write(&tiff, binary.BigEndian, uint32(0))

	payload := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	var app1 bytes.Buffer
	app1.Write([]byte{0xFF, 0xE1})
	_ = binary.Write(&app1, binary.BigEndian, uint16(len(payload)+2))
	app1.Write(payload)

	var out bytes.Buffer
	out.Write(jpegBytes[:2])
	out.Write(app1.Bytes())
	out.Write(jpegBytes[2:])
	return out.Bytes()
}

func assertEXIFOrientation(t *testing.T) {
	t.Helper()
	src := image.NewRGBA(image.Rect(0, 0, 160, 80))
	for y := range 80 {
		for x := range 160 {
			c := color.RGBA{R: 20, G: 20, B: 220, A: 255}
			if x < 40 && y < 40 {
				c = color.RGBA{R: 230, G: 20, B: 20, A: 255}
			}
			src.SetRGBA(x, y, c)
		}
	}
	oriented, err := imaging.Prepare(bytes.NewReader(buildJPEGWithEXIFOrientation(t, src, 6)))
	if err != nil || oriented.MIMEType != "image/jpeg" {
		t.Fatalf("EXIF JPEG 转正失败：mime=%q err=%v", oriented.MIMEType, err)
	}
	orientedBytes, err := base64.StdEncoding.DecodeString(oriented.Data)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := imaging.Decode(orientedBytes, 2048)
	if err != nil {
		t.Fatal(err)
	}
	if b := decoded.Bounds(); b.Dx() != 80 || b.Dy() != 160 {
		t.Fatalf("EXIF Orientation=6 转正尺寸 = %dx%d，期望 80x160", b.Dx(), b.Dy())
	}
	r, g, b, _ := decoded.At(70, 10).RGBA()
	if r < g*2 || r < b*2 {
		t.Fatalf("转正后右上角像素未呈红色：r=%d g=%d b=%d", r, g, b)
	}
}

// 集成验证：真实图片缩放上限、透明度格式选择、EXIF 方向转正、小图无损直通与非法格式拒绝。
func TestPrepareAndDecodeImageFormatsScalingAndEXIF(t *testing.T) {
	smallBytes := encodePNG(t, image.NewRGBA(image.Rect(0, 0, 32, 24)))
	kept, err := imaging.Prepare(bytes.NewReader(smallBytes))
	if err != nil || kept.MIMEType != "image/png" {
		t.Fatalf("小图直通失败：mime=%q err=%v", kept.MIMEType, err)
	}
	if rawKept, err := base64.StdEncoding.DecodeString(kept.Data); err != nil ||
		!bytes.Equal(rawKept, smallBytes) {
		t.Fatal("无需处理的 PNG 未原样保留")
	}

	bigOpaque := image.NewRGBA(image.Rect(0, 0, 2056, 128))
	for y := range 128 {
		for x := range 2056 {
			bigOpaque.SetRGBA(x, y, color.RGBA{R: 20, G: 80, B: 180, A: 255})
		}
	}
	resOpaque, err := imaging.Prepare(bytes.NewReader(encodePNG(t, bigOpaque)))
	if err != nil || resOpaque.MIMEType != "image/jpeg" {
		t.Fatalf("超限不透明图应重编为 JPEG：mime=%q err=%v", resOpaque.MIMEType, err)
	}
	decOpaque, err := base64.StdEncoding.DecodeString(resOpaque.Data)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(decOpaque)); err != nil ||
		cfg.Width != 2048 || cfg.Height >= 128 {
		t.Fatalf("不透明图缩放尺寸 = %dx%d（%v），期望宽 2048 且等比缩小", cfg.Width, cfg.Height, err)
	}

	bigAlpha := image.NewRGBA(image.Rect(0, 0, 2056, 128))
	bigAlpha.SetRGBA(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 128})
	if res, err := imaging.Prepare(bytes.NewReader(encodePNG(t, bigAlpha))); err != nil ||
		res.MIMEType != "image/png" {
		t.Fatalf("超限透明图应保留 PNG：mime=%q err=%v", res.MIMEType, err)
	}

	assertEXIFOrientation(t)

	if _, err := imaging.Prepare(strings.NewReader("not an image")); !errors.Is(
		err, imaging.ErrUnsupported,
	) {
		t.Fatalf("非法格式错误 = %v，期望 ErrUnsupported", err)
	}
}

func TestFitPreviewScalingEXIFAndCorrupt(t *testing.T) {
	t.Parallel()

	// 1. 小图且方向正常时无损直通原字节并返回原始尺寸。
	small := encodePNG(t, image.NewRGBA(image.Rect(0, 0, 64, 32)))
	out, w, h, err := imaging.FitPreview(small, 200)
	if err != nil || w != 64 || h != 32 || !bytes.Equal(out, small) {
		t.Fatalf("小图直通异常：w=%d h=%d same=%v err=%v", w, h, bytes.Equal(out, small), err)
	}

	// 2. 超过目标 edge 时等比缩放，原始宽高元数据保留真实值。
	large := encodePNG(t, image.NewRGBA(image.Rect(0, 0, 400, 200)))
	scaled, w, h, err := imaging.FitPreview(large, 100)
	if err != nil || w != 400 || h != 200 {
		t.Fatalf("超限图元信息异常：w=%d h=%d err=%v", w, h, err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(scaled))
	if err != nil || cfg.Width != 100 || cfg.Height != 50 {
		t.Fatalf("缩放结果 = %dx%d（%v），期望 100x50", cfg.Width, cfg.Height, err)
	}

	// 3. EXIF Orientation=6（旋转 90 度）应交换报告宽高并转正编码像素。
	src := image.NewRGBA(image.Rect(0, 0, 120, 60))
	oriented, w, h, err := imaging.FitPreview(buildJPEGWithEXIFOrientation(t, src, 6), 1600)
	if err != nil || w != 60 || h != 120 {
		t.Fatalf("EXIF 转正宽高异常：w=%d h=%d err=%v", w, h, err)
	}
	ocfg, _, err := image.DecodeConfig(bytes.NewReader(oriented))
	if err != nil || ocfg.Width != 60 || ocfg.Height != 120 {
		t.Fatalf("EXIF 转正输出尺寸 = %dx%d（%v），期望 60x120", ocfg.Width, ocfg.Height, err)
	}

	// 4. 头部合法但正文截断的 PNG 不应直通，必须报错拦截。
	truncated := small[:len(small)/2]
	if _, _, _, err := imaging.FitPreview(truncated, 1600); err == nil {
		t.Fatal("截断损坏的 PNG 应报错，实际却直通返回")
	}
}
