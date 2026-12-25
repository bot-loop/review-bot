package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// argWriter는 stderr와 그 명령의 플래그다. say가 오류의 경로를 플래그 이름으로 바꿀 때 쓴다.
type argWriter struct {
	io.Writer
	fl *flag.FlagSet
}

// parseArgs는 args를 읽고, 오류의 경로를 플래그 이름으로 적는 stderr를 돌려준다.
// flag 패키지의 문구는 받은 값을 인용하므로 쓰지 않고 몇 번째 인자인지 적는다.
func parseArgs(fl *flag.FlagSet, args []string, stderr io.Writer) (io.Writer, bool) {
	help := fl.Usage
	fl.Usage = func() {}
	fl.SetOutput(io.Discard)
	err := fl.Parse(args)
	fl.SetOutput(stderr)
	if err == nil {
		return argWriter{Writer: stderr, fl: fl}, true
	}
	if !errors.Is(err, flag.ErrHelp) {
		say(stderr, badArg(fl, args, err))
	}
	help()
	return stderr, false
}

func badArg(fl *flag.FlagSet, args []string, err error) string {
	n := len(args) - fl.NArg() // 읽은 인자 수. 틀린 인자가 마지막이다
	if strings.HasPrefix(err.Error(), "bad flag syntax") {
		n++ // 이때만 틀린 인자를 읽은 것으로 세지 않는다
	}
	msg := fmt.Sprintf("명령줄의 %d번째 인자를 해석할 수 없다", n)
	// 등록한 플래그의 이름만 적는다. 받은 글자를 그대로 적지 않는다.
	flagAt := func(i int) string {
		if i < 0 || !strings.HasPrefix(args[i], "-") {
			return ""
		}
		name, _, _ := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		if f := fl.Lookup(name); f != nil {
			return f.Name
		}
		return ""
	}
	name := flagAt(n - 1)
	if name == "" && !strings.HasPrefix(args[n-1], "-") {
		name = flagAt(n - 2)
	}
	if name != "" {
		msg += "(--" + name + ")"
	}
	return msg
}

// say는 stderr에 한 줄 쓴다. 오류는 경로를 플래그 이름으로 바꾸고 한 줄로 만든다.
// stderr 쓰기 실패는 보고할 곳이 없어 버린다.
func say(w io.Writer, a ...any) {
	out := make([]any, len(a))
	for i, v := range a {
		if err, ok := v.(error); ok {
			v = strings.Join(strings.Fields(withoutPaths(w, err)), " ")
		}
		out[i] = v
	}
	_, _ = fmt.Fprintln(w, out...)
}

// sizeError는 한도를 넘은 입력 파일이다. 경로는 say가 플래그 이름으로 바꿔 적는다.
type sizeError struct {
	path  string
	limit int64
}

func (e *sizeError) Error() string {
	return fmt.Sprintf("입력이 크기 한도(%d바이트)를 넘었다", e.limit)
}

// placedError는 경로 대신 자리를 적은 파일 오류다. 설정 파일 안의 경로나 여러 번 받는 플래그에 쓴다.
type placedError struct {
	place string
	err   error
}

func (e *placedError) Error() string { return e.place + ": " + cause(e.err).Error() }
func (e *placedError) Unwrap() error { return e.err }

// cause는 파일 오류에서 경로를 뺀 까닭이다.
func cause(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		return linkErr.Err
	}
	return err
}

// withoutPaths는 err의 문구에서 파일 경로를 플래그 이름으로 바꾼다.
func withoutPaths(w io.Writer, err error) string {
	msg := err.Error()
	var walk func(error)
	walk = func(err error) {
		switch e := err.(type) {
		case *placedError:
			return // 자리를 이미 적었다. 안쪽 경로는 명령줄이 아니라 설정에서 왔을 수 있다
		case *sizeError:
			msg = strings.ReplaceAll(msg, e.Error(), argName(w, e.path)+": "+e.Error())
			return
		case *fs.PathError:
			msg = strings.ReplaceAll(msg, e.Error(), argName(w, e.Path)+": "+e.Err.Error())
			return
		case *os.LinkError:
			msg = strings.ReplaceAll(msg, e.Error(), argName(w, e.New)+": "+e.Err.Error())
			return
		}
		switch e := err.(type) {
		case interface{ Unwrap() error }:
			if next := e.Unwrap(); next != nil {
				walk(next)
			}
		case interface{ Unwrap() []error }:
			for _, next := range e.Unwrap() {
				walk(next)
			}
		}
	}
	walk(err)
	return msg
}

// argName은 path를 준 플래그의 이름이다. 플래그가 폴더면 그 안의 상대 경로를 붙인다.
// 붙는 이름은 코드가 정한 것과 형식을 확인한 것(<주>.yaml, 사례 이름, pr-<번호>)뿐이다.
func argName(w io.Writer, path string) string {
	aw, ok := w.(argWriter)
	if !ok {
		return "파일"
	}
	var names []string
	best := ""
	aw.fl.VisitAll(func(f *flag.Flag) {
		v := f.Value.String()
		if v == "" {
			return
		}
		rel, err := filepath.Rel(v, path)
		if err != nil || !filepath.IsLocal(rel) {
			return
		}
		switch {
		case names == nil || len(rel) < len(best):
			names, best = []string{"--" + f.Name}, rel
		case rel == best:
			names = append(names, "--"+f.Name)
		}
	})
	if names == nil {
		return "파일"
	}
	name := strings.Join(names, ",")
	if best != "." {
		name += "의 " + best
	}
	return name
}

// writeFailure는 out에 쓰지 못한 오류다. 임시 파일의 경로를 out으로 바꾼다.
func writeFailure(out string, err error) error {
	return &fs.PathError{Op: "write", Path: out, Err: cause(err)}
}
