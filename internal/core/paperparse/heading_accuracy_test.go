package paperparse

import "testing"

func TestHeadingVariantsRejectProseAndMeasurements(t *testing.T) {
	for _, tc := range []struct {
		text  string
		level int
	}{
		{"第十一节 实验方法", 2}, {"（一）研究背景", 2}, {"（1）样本选择", 2}, {"1.2.3.4四级标题", 4},
		{"1.2.3.4.5 过深编号", 0}, {"8.7×10-2", 0}, {"2026 年实验数据", 0}, {"1.2 mm 厚度", 0}, {"（1）加入试剂。", 0},
	} {
		got, ok := parseHeading(tc.text)
		if ok != (tc.level > 0) || ok && got.Level != tc.level {
			t.Errorf("parseHeading(%q)=%#v,%t want level %d", tc.text, got, ok, tc.level)
		}
	}
}
