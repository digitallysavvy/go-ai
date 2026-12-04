package ai

import (
	"fmt"
	"reflect"
	"testing"
)

func TestR117coreListFuncFields(t *testing.T) {
	for _, v := range []interface{}{GenerateTextOptions{}, StreamTextOptions{}} {
		rt := reflect.TypeOf(v)
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			k := f.Type.Kind()
			if k == reflect.Func || (k == reflect.Slice && f.Type.Elem().Kind() == reflect.Func) || k == reflect.Interface {
				fmt.Println(rt.Name(), f.Name, f.Type)
			}
		}
	}
}
