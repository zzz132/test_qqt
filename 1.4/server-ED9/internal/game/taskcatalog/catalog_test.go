package taskcatalog

import (
	"archive/zip"
	"bytes"
	"golang.org/x/text/encoding/simplifiedchinese"
	"strings"
	"testing"
)

func archive(t *testing.T, files [][2]string) *zip.Reader {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, f := range files {
		v, e := w.Create(f[0])
		if e != nil {
			t.Fatal(e)
		}
		text, e := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(f[1]))
		if e != nil {
			t.Fatal(e)
		}
		if _, e = v.Write(text); e != nil {
			t.Fatal(e)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	z, e := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if e != nil {
		t.Fatal(e)
	}
	return z
}
func TestPreserveNativeFields(t *testing.T) {
	z := archive(t, [][2]string{{"task.xml", `<TASK><DAY id="6" tasks="1,5006"/><PERIOD start="01:00:00" end="12:00:00"/></TASK>`}, {"1.xml", `<?xml version="1.0" encoding="gb2312"?><Task Name="新手练习"><PreConditions><PreCondition type="4"><id/><value/></PreCondition></PreConditions><PostConditions><PostCondition type="2"><id>4</id><value>30</value><maps>911</maps></PostCondition></PostConditions><Awards><award type="1"><id>1667</id><value>1</value><AvailPeriod>2</AvailPeriod></award></Awards><Items><item id="96" rate="999" num="1"/></Items></Task>`}})
	c, e := Parse(z)
	if e != nil {
		t.Fatal(e)
	}
	d := c.Definitions[1]
	if d.Name != "新手练习" || d.Preconditions.Conditions[0].Value != "" || d.Postconditions[0].ID != "4" || d.Awards.Entries[0].AvailableDays != "2" || d.Items[0].Rate != "999" {
		t.Fatalf("lost native fields: %+v", d)
	}
	if len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], "5006") {
		t.Fatal(c.Warnings)
	}
}
func TestRejectInvalidCatalog(t *testing.T) {
	for _, files := range [][][2]string{
		{{"1.xml", `<Task/>`}},
		{{"task.xml", `<TASK/>`}, {"task.xml", `<TASK/>`}},
		{{"task.xml", `<TASK><DAY id="32"/></TASK>`}},
		{{"task.xml", `<TASK><DAY id="1" tasks="1,1"/></TASK>`}},
		{{"task.xml", `<TASK/>`}, {"1.xml", `<Task/>`}, {"1.xml", `<Task/>`}},
		{{"task.xml", `<TASK/>`}, {"../1.xml", `<Task/>`}},
		{{"task.xml", `<TASK/>`}, {"1.xml", `<Task/><Task/>`}},
	} {
		if _, e := Parse(archive(t, files)); e == nil {
			t.Fatalf("accepted invalid catalog %+v", files)
		}
	}
}
