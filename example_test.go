package jsonmend_test

import (
	"fmt"

	"github.com/fgn/jsonmend"
)

func ExampleRepair() {
	out, err := jsonmend.Repair(`{name: 'Alice', active: True, items: [1, 2,]`)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output:
	// {"name": "Alice", "active": true, "items": [1, 2]}
}

func ExampleAppendRepair() {
	buf := make([]byte, 0, 128)
	buf = append(buf, "payload="...)
	out, err := jsonmend.AppendRepair(buf, []byte(`{"status":"ok","note":"line1\nline2`))
	if err != nil {
		panic(err)
	}
	fmt.Println(string(out))
	// Output:
	// payload={"status":"ok","note":"line1\nline2"}
}

func ExampleOptions_Repair_extractJSON() {
	opts := jsonmend.Options{ExtractJSON: true}
	input := "Here is the summary:\n```json\n{ok: True, count: 3,}\n```\nDone."
	out, err := opts.Repair(input)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output:
	// {"ok": true, "count": 3}
}

func ExampleValid() {
	fmt.Println(jsonmend.Valid([]byte(`{"ok":true}`)))
	fmt.Println(jsonmend.Valid([]byte(`{"ok":true,`)))
	// Output:
	// true
	// false
}

func ExampleValidString() {
	fmt.Println(jsonmend.ValidString(`{"ok":true}`))
	fmt.Println(jsonmend.ValidString(`{"ok":true`))
	// Output:
	// true
	// false
}
