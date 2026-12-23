package tool

import (
	"fmt"
	"strings"
)

// The limits of limitedOutput. Errors are usually at the end of an output.
const (
	maxOutputHead = 10_000
	maxOutputTail = 20_000
)

// limitedOutput keeps the start and the end of what's written to it.
type limitedOutput struct {
	head, tail []byte
	// omitted counts the bytes between head and tail.
	omitted int
}

func (o *limitedOutput) Write(data []byte) (int, error) {
	fits := min(len(data), maxOutputHead-len(o.head))
	o.head = append(o.head, data[:fits]...)
	o.tail = append(o.tail, data[fits:]...)
	if excess := len(o.tail) - maxOutputTail; excess > 0 {
		o.omitted += excess
		o.tail = append(o.tail[:0], o.tail[excess:]...)
	}
	return len(data), nil
}

// String returns the output as valid UTF-8, with a note where something is left out.
func (o *limitedOutput) String() string {
	text := string(o.head)
	if o.omitted > 0 {
		text += fmt.Sprintf("\n[%d bytes are left out]\n", o.omitted)
	}
	return strings.ToValidUTF8(text+string(o.tail), "\uFFFD")
}

// withFinalNewline returns the output with a newline at the end, unless it's empty.
func (o *limitedOutput) withFinalNewline() string {
	text := o.String()
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text
}
