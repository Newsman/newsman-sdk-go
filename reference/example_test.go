package reference_test

import (
	"fmt"

	"github.com/Newsman/newsman-sdk-go/reference"
)

func ExampleDescribe() {
	op, ok := reference.Describe("subscriber.saveSubscribe")
	if !ok {
		return
	}
	fmt.Println(op.GoName, op.HTTP, op.Effect)
	fmt.Println(op.Params.Names())
	// Output:
	// Subscriber.SaveSubscribe POST write
	// [list_id email firstname lastname ip props]
}
