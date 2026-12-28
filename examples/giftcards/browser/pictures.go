//go:build js

package browser

import (
	"fmt"
	"math"
	"syscall/js"
)

func load(url string) (js.Value, error) {
	img := window.Get("Image").New()
	img.Set("src", url)
	_, err := await(img.Call("decode"))
	return img, err
}

// Hold takes a picture as a data: URL and gives a short one that is good while
// the page is open, with its width and its height.
func Hold(data string) ([]string, error) {
	answer, err := await(window.Call("fetch", data))
	if err != nil {
		return nil, err
	}
	blob, err := await(answer.Call("blob"))
	if err != nil {
		return nil, err
	}
	url := window.Get("URL").Call("createObjectURL", blob).String()
	img, err := load(url)
	if err != nil {
		Release(url)
		return nil, err
	}
	return []string{url, fmt.Sprint(img.Get("naturalWidth").Int()), fmt.Sprint(img.Get("naturalHeight").Int())}, nil
}

func Release(url string) { window.Get("URL").Call("revokeObjectURL", url) }

// Cut gives the part of a picture that is seen in a frame of that ratio, as the
// data: URL of a JPEG. With zoom 1 it is as large as fits; x and y say where in
// what is left, from 0 to 1.
func Cut(url string, ratio, x, y, zoom float64) (string, error) {
	img, err := load(url)
	if err != nil {
		return "", err
	}
	w, h := img.Get("naturalWidth").Float(), img.Get("naturalHeight").Float()
	cw := math.Min(w, h*ratio) / zoom
	ch := cw / ratio
	out := math.Min(cw, 2400)
	canvas := window.Get("document").Call("createElement", "canvas")
	canvas.Set("width", math.Round(out))
	canvas.Set("height", math.Round(out/ratio))
	c := canvas.Call("getContext", "2d")
	c.Set("fillStyle", "#fff")
	c.Call("fillRect", 0, 0, canvas.Get("width"), canvas.Get("height"))
	c.Call("drawImage", img, (w-cw)*x, (h-ch)*y, cw, ch, 0, 0, canvas.Get("width"), canvas.Get("height"))
	return canvas.Call("toDataURL", "image/jpeg", 0.9).String(), nil
}
