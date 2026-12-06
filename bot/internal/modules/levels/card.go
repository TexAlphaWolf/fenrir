package levels

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"sync"

	"github.com/fogleman/gg"
	"github.com/golang/freetype/truetype"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
)

// Rank card size in pixels.
const (
	CardWidth  = 934
	CardHeight = 282
)

// Card holds everything drawn on a rank card.
type Card struct {
	Name     string
	Avatar   image.Image // may be nil
	Level    int
	Rank     int // 0 = unranked
	Current  int64
	Required int64
	Accent   color.Color

	// Localized labels.
	RankLabel  string
	LevelLabel string
}

var (
	fontsOnce             sync.Once
	fontRegular, fontBold *truetype.Font
	fontErr               error
)

func loadFonts() error {
	fontsOnce.Do(func() {
		if fontRegular, fontErr = truetype.Parse(goregular.TTF); fontErr != nil {
			return
		}
		fontBold, fontErr = truetype.Parse(gobold.TTF)
	})
	return fontErr
}

func face(f *truetype.Font, size float64) font.Face {
	return truetype.NewFace(f, &truetype.Options{Size: size, Hinting: font.HintingFull})
}

// Default card colours.
var (
	DefaultAccent = color.RGBA{R: 0x4F, G: 0xB3, B: 0xBF, A: 0xFF}
	bgTop         = color.RGBA{R: 0x10, G: 0x17, B: 0x21, A: 0xFF}
	bgBottom      = color.RGBA{R: 0x1B, G: 0x26, B: 0x33, A: 0xFF}
	trackColor    = color.RGBA{R: 0x2A, G: 0x37, B: 0x45, A: 0xFF}
	mutedText     = color.RGBA{R: 0x9A, G: 0xA8, B: 0xB5, A: 0xFF}
	white         = color.RGBA{R: 0xF2, G: 0xF5, B: 0xF7, A: 0xFF}
)

// RenderPNG draws the card and encodes it as PNG.
func RenderPNG(c Card) ([]byte, error) {
	img, err := Render(c)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err = png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Render draws the card.
func Render(c Card) (image.Image, error) {
	if err := loadFonts(); err != nil {
		return nil, fmt.Errorf("load fonts: %w", err)
	}
	if c.Accent == nil {
		c.Accent = DefaultAccent
	}

	dc := gg.NewContext(CardWidth, CardHeight)

	// Background: rounded panel with a vertical gradient.
	grad := gg.NewLinearGradient(0, 0, 0, CardHeight)
	grad.AddColorStop(0, bgTop)
	grad.AddColorStop(1, bgBottom)
	dc.DrawRoundedRectangle(0, 0, CardWidth, CardHeight, 28)
	dc.SetFillStyle(grad)
	dc.Fill()

	// Accent stripe on the left edge, clipped to the rounded panel.
	dc.DrawRoundedRectangle(0, 0, CardWidth, CardHeight, 28)
	dc.Clip()
	dc.DrawRectangle(0, 0, 10, CardHeight)
	dc.SetColor(c.Accent)
	dc.Fill()
	dc.ResetClip()

	// Avatar with an accent ring.
	const avatarSize, avatarX, avatarY = 180.0, 52.0, 51.0
	cx, cy := avatarX+avatarSize/2, avatarY+avatarSize/2
	dc.DrawCircle(cx, cy, avatarSize/2+6)
	dc.SetColor(c.Accent)
	dc.Fill()
	dc.DrawCircle(cx, cy, avatarSize/2+2)
	dc.SetColor(bgTop)
	dc.Fill()
	drawAvatar(dc, c.Avatar, avatarX, avatarY, avatarSize)

	const left, right = 270.0, CardWidth - 50.0

	// Rank and level, right-aligned on the top row: "RANK #3   LEVEL 7".
	x := right
	x = drawStat(dc, x, 94, c.LevelLabel, fmt.Sprint(c.Level), c.Accent)
	if c.Rank > 0 {
		drawStat(dc, x-36, 94, c.RankLabel, "#"+fmt.Sprint(c.Rank), white)
	}

	// Name, shortened to fit before the stats.
	dc.SetFontFace(face(fontBold, 40))
	dc.SetColor(white)
	dc.DrawStringAnchored(fitText(dc, c.Name, 380), left, 164, 0, 0)

	// XP text above the bar.
	dc.SetFontFace(face(fontRegular, 24))
	dc.SetColor(mutedText)
	dc.DrawStringAnchored(fmt.Sprintf("%s / %s XP", formatInt(c.Current), formatInt(c.Required)), right, 164, 1, 0)

	// Progress bar.
	const barY, barH = 192.0, 38.0
	barW := right - left
	dc.DrawRoundedRectangle(left, barY, barW, barH, barH/2)
	dc.SetColor(trackColor)
	dc.Fill()

	ratio := 0.0
	if c.Required > 0 {
		ratio = math.Max(0, math.Min(1, float64(c.Current)/float64(c.Required)))
	}
	if fill := barW * ratio; fill > 0 {
		fill = math.Max(fill, barH) // keep the rounded end visible for tiny values
		dc.DrawRoundedRectangle(left, barY, fill, barH, barH/2)
		dc.SetColor(c.Accent)
		dc.Fill()
	}

	return dc.Image(), nil
}

// drawStat draws "LABEL value" ending at x and returns where it starts.
func drawStat(dc *gg.Context, x, y float64, label, value string, valueColor color.Color) float64 {
	dc.SetFontFace(face(fontBold, 52))
	vw, _ := dc.MeasureString(value)
	dc.SetColor(valueColor)
	dc.DrawStringAnchored(value, x, y, 1, 0)

	dc.SetFontFace(face(fontRegular, 22))
	lw, _ := dc.MeasureString(label)
	dc.SetColor(mutedText)
	dc.DrawStringAnchored(label, x-vw-12, y, 1, 0)
	return x - vw - 12 - lw
}

func drawAvatar(dc *gg.Context, avatar image.Image, x, y, size float64) {
	dc.Push()
	defer func() {
		dc.Pop()
		dc.ResetClip() // gg keeps the clip mask across Pop
	}()
	dc.DrawCircle(x+size/2, y+size/2, size/2)
	dc.Clip()
	if avatar == nil {
		dc.SetColor(trackColor)
		dc.DrawRectangle(x, y, size, size)
		dc.Fill()
		return
	}
	b := avatar.Bounds()
	scale := size / math.Min(float64(b.Dx()), float64(b.Dy()))
	dc.Translate(x, y)
	dc.Scale(scale, scale)
	dc.DrawImage(avatar, -b.Min.X, -b.Min.Y)
}

// fitText shortens s with an ellipsis until it fits in width.
func fitText(dc *gg.Context, s string, width float64) string {
	if w, _ := dc.MeasureString(s); w <= width {
		return s
	}
	runes := []rune(s)
	for len(runes) > 1 {
		runes = runes[:len(runes)-1]
		candidate := strings.TrimSpace(string(runes)) + "…"
		if w, _ := dc.MeasureString(candidate); w <= width {
			return candidate
		}
	}
	return "…"
}

// formatInt writes 12345 as 12.3K and 1234567 as 1.2M, like most level bots.
func formatInt(n int64) string {
	switch {
	case n >= 1_000_000:
		return trimZero(fmt.Sprintf("%.1f", float64(n)/1_000_000)) + "M"
	case n >= 10_000:
		return trimZero(fmt.Sprintf("%.1f", float64(n)/1_000)) + "K"
	default:
		return fmt.Sprint(n)
	}
}

func trimZero(s string) string { return strings.TrimSuffix(s, ".0") }
