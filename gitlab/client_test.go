package gitlab

import (
	"errors"
	"reflect"
	"testing"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

func TestNew(t *testing.T) {
	c, err := New("t")
	if err != nil || c.BaseURL() != DefaultBaseURL || c.Backend() != gitoperationslib.BackendGitLab || c.Capabilities() != 0 {
		t.Fatalf("%v %+v", err, c)
	}
	if c, err = New("t", WithBaseURL("https://git.example.org/gitlab/")); err != nil || c.BaseURL() != "https://git.example.org/gitlab" {
		t.Errorf("self-managed: %v %v", err, c)
	}
	for _, bad := range []string{"git.example.org", "ftp://git.example.org", "https://", "://x"} {
		if _, err := New("t", WithBaseURL(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// Until the backend is written, every method of every area answers
// ErrNotSupported, with no request (the client has no transport to make one).
func TestEveryAreaNotSupported(t *testing.T) {
	c, _ := New("t")
	errorType := reflect.TypeFor[error]()
	checked := 0
	var check func(name string, area reflect.Value, depth int)
	check = func(name string, area reflect.Value, depth int) {
		for i := range area.NumMethod() {
			method := area.Type().Method(i)
			ft := area.Method(i).Type()
			args := make([]reflect.Value, ft.NumIn())
			for j := range args {
				args[j] = reflect.Zero(ft.In(j))
			}
			call := area.Method(i).Call
			if ft.IsVariadic() {
				call = area.Method(i).CallSlice
			}
			out := call(args)
			if len(out) == 0 {
				t.Errorf("%s.%s returns nothing", name, method.Name)
				continue
			}
			last := out[len(out)-1]
			if last.Kind() == reflect.Interface && !last.Type().Implements(errorType) {
				if depth < 3 { // an accessor (CI().Runs(), Account().Tokens()...): check its own methods
					check(name+"."+method.Name, last.Elem(), depth+1)
				}
				continue
			}
			checked++
			err, _ := last.Interface().(error)
			if !errors.Is(err, gitoperationslib.ErrNotSupported) {
				t.Errorf("%s.%s: err = %v, want ErrNotSupported", name, method.Name, err)
			}
		}
	}
	cv := reflect.ValueOf(gitoperationslib.Client(c))
	for i := range cv.NumMethod() {
		name := cv.Type().Method(i).Name
		if name == "Backend" || name == "Capabilities" || name == "BaseURL" {
			continue
		}
		check(name, cv.Method(i).Call(nil)[0].Elem(), 1)
	}
	if checked < 200 { // the root interfaces have well over that many methods
		t.Errorf("only %d methods checked", checked)
	}
}
