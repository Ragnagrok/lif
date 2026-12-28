//go:build js

// Package browser is what the portal asks of the browser that Vef has no word for.
package browser

import (
	"errors"
	"fmt"
	"syscall/js"
)

var window = js.Global()

// Copy puts a text where Ctrl+V takes it from.
func Copy(text string) error {
	_, err := await(window.Get("navigator").Get("clipboard").Call("writeText", text))
	return err
}

// Download goes to an address of a file, which the page does not leave for.
func Download(address string) {
	a := window.Get("document").Call("createElement", "a")
	a.Set("href", address)
	a.Set("download", "")
	window.Get("document").Get("body").Call("appendChild", a)
	a.Call("click")
	a.Call("remove")
}

// Remember keeps something while this tab is open, and Remembered is it, or "".
func Remember(key, text string) { window.Get("sessionStorage").Call("setItem", key, text) }

func Remembered(key string) string {
	if v := window.Get("sessionStorage").Call("getItem", key); v.Type() == js.TypeString {
		return v.String()
	}
	return ""
}

func Forget() { window.Get("sessionStorage").Call("clear") }

var stay = js.FuncOf(func(_ js.Value, args []js.Value) any { args[0].Call("preventDefault"); return "" })

// Holding is whether leaving the page would lose something: the browser asks before.
func Holding(yes bool) {
	if !yes {
		window.Set("onbeforeunload", js.Null())
		return
	}
	window.Set("onbeforeunload", stay)
}

// Whereabouts is the latitude and longitude of whoever looks. The browser asks them first.
func Whereabouts() (string, error) {
	type end struct {
		at  string
		err error
	}
	ended := make(chan end, 1)
	yes := js.FuncOf(func(_ js.Value, args []js.Value) any {
		at := args[0].Get("coords")
		ended <- end{at: fmt.Sprintf("%.5f,%.5f", at.Get("latitude").Float(), at.Get("longitude").Float())}
		return nil
	})
	no := js.FuncOf(func(_ js.Value, args []js.Value) any {
		why := "No pudimos saber dónde estás. Probá de nuevo."
		if args[0].Get("code").Int() == 1 {
			why = "Tu navegador no nos deja saber dónde estás. Permitilo en sus ajustes, al lado de la dirección de la página, y probá de nuevo."
		}
		ended <- end{err: errors.New(why)}
		return nil
	})
	defer yes.Release()
	defer no.Release()
	place := window.Get("navigator").Get("geolocation")
	if place.IsUndefined() {
		return "", errors.New("Tu navegador no sabe decir dónde estás.")
	}
	place.Call("getCurrentPosition", yes, no, map[string]any{"timeout": 20000, "maximumAge": 300000})
	e := <-ended
	return e.at, e.err
}

// Square takes the middle of an image, as wide as it is high, of size pixels at most. Both
// are URLs that have the image whole.
func Square(url string, size int) (string, error) {
	image := window.Get("Image").New()
	image.Set("src", url)
	if _, err := await(image.Call("decode")); err != nil {
		return "", errors.New("Esa imagen no se puede abrir")
	}
	w, h := image.Get("naturalWidth").Int(), image.Get("naturalHeight").Int()
	side := min(w, h)
	to := min(side, size)
	canvas := window.Get("document").Call("createElement", "canvas")
	canvas.Set("width", to)
	canvas.Set("height", to)
	canvas.Call("getContext", "2d").Call("drawImage", image, (w-side)/2, (h-side)/2, side, side, 0, 0, to, to)
	return canvas.Call("toDataURL", "image/png").String(), nil
}

func await(promise js.Value) (js.Value, error) {
	type end struct {
		value js.Value
		err   error
	}
	ended := make(chan end, 1)
	first := func(args []js.Value) js.Value {
		if len(args) == 0 {
			return js.Undefined()
		}
		return args[0]
	}
	var yes, no js.Func
	yes = js.FuncOf(func(_ js.Value, args []js.Value) any { ended <- end{value: first(args)}; return nil })
	no = js.FuncOf(func(_ js.Value, args []js.Value) any {
		ended <- end{err: errors.New(first(args).Call("toString").String())}
		return nil
	})
	defer yes.Release()
	defer no.Release()
	promise.Call("then", yes, no)
	e := <-ended
	return e.value, e.err
}
