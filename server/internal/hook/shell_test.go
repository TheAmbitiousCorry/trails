package hook

import (
	"reflect"
	"testing"
)

func TestReadOperands(t *testing.T) {
	type want struct {
		ops []string
		ok  bool
	}
	cases := []struct {
		cmd string
		want
	}{
		// plain readers
		{"cat src/a.go", want{[]string{"src/a.go"}, true}},
		{"cat 'src/a.go'", want{[]string{"src/a.go"}, true}},
		{`cat "src/my file.go"`, want{[]string{"src/my file.go"}, true}},
		{`cat src/my\ file.go`, want{[]string{"src/my file.go"}, true}},
		{"cat -n src/a.go src/b.go", want{[]string{"src/a.go", "src/b.go"}, true}},
		{"cat -- -weird.go", want{[]string{"-weird.go"}, true}},
		{"/usr/bin/cat src/a.go", want{[]string{"src/a.go"}, true}},
		{"head -n 20 src/a.go", want{[]string{"src/a.go"}, true}},
		{"head -20 src/a.go", want{[]string{"src/a.go"}, true}},
		{"tail -n +5 src/a.go", want{[]string{"src/a.go"}, true}},
		{"tail -c 100 src/a.go", want{[]string{"src/a.go"}, true}},
		{"less src/a.go", want{[]string{"src/a.go"}, true}},
		{"bat -r 10:20 src/a.go", want{[]string{"src/a.go"}, true}},
		{"nl src/a.go", want{[]string{"src/a.go"}, true}},
		// sed
		{"sed -n '10,20p' src/a.go", want{[]string{"src/a.go"}, true}},
		{"sed -e 's/a/b/' -n src/a.go", want{[]string{"src/a.go"}, true}},
		{"sed 's/a/b/' src/a.go", want{[]string{"src/a.go"}, true}},
		{"sed -i 's/a/b/' src/a.go", want{nil, false}},
		{"sed --in-place s/a/b/ src/a.go", want{nil, false}},
		{"sed -n '1,5p'", want{[]string{}, true}},
		// awk
		{"awk '{print $1}' src/a.go", want{[]string{"src/a.go"}, true}},
		{"awk -F: '{print $1}' src/a.go", want{[]string{"src/a.go"}, true}},
		{`awk 'BEGIN{system("rm x")}' src/a.go`, want{nil, false}},
		{"awk '{print > \"out\"}' src/a.go", want{nil, false}},
		// grep and rg: the first word that is not an option is the pattern
		{"rg 'invoice numbering'", want{[]string{}, true}},
		{"rg -n foo src/a.go", want{[]string{"src/a.go"}, true}},
		{"rg -g '*.go' foo src/a.go docs", want{[]string{"src/a.go", "docs"}, true}},
		{"rg -t md foo src/a.go", want{[]string{"src/a.go"}, true}},
		{"grep -ri x .", want{[]string{"."}, true}},
		{"grep -e foo -e bar src/a.go", want{[]string{"src/a.go"}, true}},
		{"grep --include=*.go -n foo src/a.go", want{[]string{"src/a.go"}, true}},
		{"grep -A 3 foo src/a.go", want{[]string{"src/a.go"}, true}},
		{"egrep 'a|b' src/a.go", want{[]string{"src/a.go"}, true}},
		// pipelines of readers
		{"cat src/a.go | head -5", want{[]string{"src/a.go"}, true}},
		{"head -50 src/a.go | grep foo | wc -l", want{[]string{"src/a.go"}, true}},
		{"grep -n foo src/a.go | sed -n '1,3p'", want{[]string{"src/a.go"}, true}},
		{"cat src/a.go | xargs rm", want{nil, false}},
		{"cat src/a.go | tee out.txt", want{nil, false}},
		{"cat src/a.go | sh", want{nil, false}},
		{"cat src/a.go | sed -i s/a/b/ x", want{nil, false}},
		// anything with a side effect or a second command is left alone
		{"cd src && cat a.go", want{nil, false}},
		{"cat a.go; rm b", want{nil, false}},
		{"cat a.go || true", want{nil, false}},
		{"cat a.go &", want{nil, false}},
		{"cat a.go\nrm b", want{nil, false}},
		{"(cat a.go)", want{nil, false}},
		{"{ cat a.go; }", want{nil, false}},
		{"cat a.go > b", want{nil, false}},
		{"cat a.go >> b", want{nil, false}},
		{"cat a.go 2>&1", want{nil, false}},
		{"cat > a.go <<EOF", want{nil, false}},
		{"cat <<EOF", want{nil, false}},
		{"cat < a.go", want{nil, false}},
		{"cat $(echo a.go)", want{nil, false}},
		{"cat `echo a.go`", want{nil, false}},
		{`cat "$(echo a.go)"`, want{nil, false}},
		{"git mv a.go b.go", want{nil, false}},
		{"git show HEAD:src/a.go", want{nil, false}},
		{"make test", want{nil, false}},
		{"xargs cat", want{nil, false}},
		{"find . -name '*.go' | xargs cat", want{nil, false}},
		{"FOO=1 cat a.go", want{nil, false}},
		{"echo hi", want{nil, false}},
		{"", want{nil, false}},
		{"   ", want{nil, false}},
		{"cat 'unterminated", want{nil, false}},
		{`cat "unterminated`, want{nil, false}},
		// operands that cannot be resolved are dropped, the rest stay
		{"cat src/*.go", want{[]string{}, true}},
		{"cat src/a?.go src/b.go", want{[]string{"src/b.go"}, true}},
		{"cat src/[ab].go", want{[]string{}, true}},
		{"cat $HOME/a.go src/b.go", want{[]string{"src/b.go"}, true}},
		{"cat ~/a.go", want{[]string{}, true}},
		{`cat "src/*.go"`, want{[]string{"src/*.go"}, true}},
	}
	for _, c := range cases {
		ops, ok := ReadOperands(c.cmd)
		if ok != c.ok || (ok && !reflect.DeepEqual(append([]string{}, ops...), c.ops)) {
			t.Errorf("%q: got %v %v, want %v %v", c.cmd, ops, ok, c.ops, c.ok)
		}
	}
}

// A command that writes a file or runs another program is never a read, whatever it reads: a refusal would hold back an effect.
func TestReadOperandsRefuseEveryWayAReaderCanWrite(t *testing.T) {
	for _, cmd := range []string{
		"sed -n '/x/w out.txt' src/a.go",
		"sed -n '/x/,/y/w out.txt' src/a.go",
		"sed -n '/x/{p;w out.txt}' src/a.go",
		"sed -n '1{w out.txt}' src/a.go",
		"sed -n 'p\nw out.txt' src/a.go",
		"sed '/x/e touch z' src/a.go",
		"sed -n '\\,x,w out.txt' src/a.go",
		"cat src/a.go | sort -o out.txt",
		"cat src/a.go | sort --output=out.txt",
		"cat src/a.go | sort -uo out.txt",
		"cat src/a.go | uniq - out.txt",
		"less -o out.txt src/a.go",
		"less --log-file=out.txt src/a.go",
		"awk -i inplace '{print}' src/a.go",
		"rg --pre ./run.sh foo src/a.go",
		"rg --pre=./run.sh foo src/a.go",
	} {
		if ops, ok := ReadOperands(cmd); ok {
			t.Errorf("%q is read as a plain read of %v", cmd, ops)
		}
	}
	for _, cmd := range []string{
		"sed -n '/w/p' src/a.go",
		"sed -n '/x/,/y/p' src/a.go",
		"sed -n '/error/p;$p' src/a.go",
		"cat src/a.go | sort -u",
		"cat src/a.go | uniq -c",
		"cat src/a.go | sort | uniq",
	} {
		if _, ok := ReadOperands(cmd); !ok {
			t.Errorf("%q is a read and was left alone", cmd)
		}
	}
}
