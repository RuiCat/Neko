// 工具 schema 测试：所有 jsonschema tag 必须能被 SDK 解析。
//
// 这条断言来自一次真实的崩溃：tag 里写了「（0=不推进时钟）」，
// SDK 把 `0=` 当成一个 EXPRESSION，直接 panic 在 AddTool 里——
// 而且是**请求到达时**才 panic（Bind 是懒加载的），服务看着起来了，
// 一调工具就空响应。
package mcpserver

import (
	"reflect"
	"strings"
	"testing"
)

// TestToolArgTagsAreParseable 遍历全部工具参数类型的 jsonschema tag。
func TestToolArgTagsAreParseable(t *testing.T) {
	types := []any{
		tickArgs{}, resolveArgs{}, worldClockArgs{},
	}
	for _, sample := range types {
		kind := reflect.TypeOf(sample)
		for index := 0; index < kind.NumField(); index++ {
			field := kind.Field(index)
			tag := field.Tag.Get("jsonschema")
			if tag == "" {
				continue
			}
			// SDK 的格式是 `名称,type,required,EXPRESSION=值`。
			// 关键词位不允许出现 `WORD=` 之外的东西，最容易踩的是
			// 描述里随手写的「0=xxx」或「a=b」。
			for _, part := range strings.Split(tag, ",") {
				part = strings.TrimSpace(part)
				if !strings.Contains(part, "=") {
					continue
				}
				key := part[:strings.Index(part, "=")]
				switch key {
				case "maximum", "minimum", "exclusiveMaximum", "exclusiveMinimum",
					"maxLength", "minLength", "pattern", "multipleOf", "format":
					continue
				}
				t.Fatalf("%s.%s 的 jsonschema tag 里有非法关键词 %q（整条: %q）——"+
					"描述里别写「x=值」，SDK 会当表达式解析并 panic",
					kind.Name(), field.Name, part, tag)
			}
		}
	}
}
