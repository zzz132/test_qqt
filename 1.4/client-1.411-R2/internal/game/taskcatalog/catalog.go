// Package taskcatalog reads native task definitions without guessing their
// protocol or condition semantics. It does not grant rewards or change profiles.
package taskcatalog

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// Numeric text stays textual: an empty value is not a confirmed zero.
type Condition struct {
	Kind                int    `xml:"type,attr"`
	ID                  string `xml:"id"`
	Value               string `xml:"value"`
	Maps                string `xml:"maps"`
	ProgressDescription string `xml:"progressDes"`
}
type Award struct {
	Kind          int    `xml:"type,attr"`
	ID            string `xml:"id"`
	Value         string `xml:"value"`
	AvailableDays string `xml:"AvailPeriod"`
}
type Item struct {
	ID     string `xml:"id,attr"`
	Rate   string `xml:"rate,attr"`
	Number string `xml:"num,attr"`
}
type Definition struct {
	XMLName       xml.Name `xml:"Task"`
	ID            int      `xml:"-"`
	Name          string   `xml:"Name,attr"`
	Mark          string   `xml:"TaskMark,attr"`
	NPCImage      string   `xml:"NpcImg,attr"`
	Description   string   `xml:"Description,attr"`
	Preconditions struct {
		ErrorInfo  string      `xml:"ErrorInfo,attr"`
		Conditions []Condition `xml:"PreCondition"`
	} `xml:"PreConditions"`
	Postconditions []Condition `xml:"PostConditions>PostCondition"`
	Awards         struct {
		ImageID     string  `xml:"ImageID,attr"`
		Description string  `xml:"Description,attr"`
		Entries     []Award `xml:"award"`
	} `xml:"Awards"`
	Items []Item `xml:"Items>item"`
}
type Period struct {
	Start string `xml:"start,attr"`
	End   string `xml:"end,attr"`
}
type Day struct {
	ID    int    `xml:"id,attr"`
	Tasks string `xml:"tasks,attr"`
}
type Schedule struct {
	XMLName xml.Name `xml:"TASK"`
	NoTask  string   `xml:"NOTASK"`
	Items   string   `xml:"ITEM"`
	Periods []Period `xml:"PERIOD"`
	Days    []Day    `xml:"DAY"`
}
type Catalog struct {
	Definitions map[int]Definition
	Schedule    Schedule
	// Missing definitions are diagnostics, never fabricated reward rules.
	Warnings []string
}

func (catalog *Catalog) TaskIDsForDay(day int) ([]int, error) {
	if catalog == nil || day < 1 || day > 31 {
		return nil, fmt.Errorf("invalid task day %d", day)
	}
	for _, entry := range catalog.Schedule.Days {
		if entry.ID == day {
			return taskIDs(entry.Tasks)
		}
	}
	return nil, fmt.Errorf("task day %d is absent", day)
}

func Load(clientRoot string) (*Catalog, error) {
	z, err := zip.OpenReader(filepath.Join(clientRoot, "config", "taskSys.pkg"))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	return Parse(&z.Reader)
}

func decode(f *zip.File, target any) error {
	const maxXML = 1 << 20
	if f.UncompressedSize64 > maxXML {
		return fmt.Errorf("%s exceeds XML size limit", f.Name)
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	d := xml.NewDecoder(io.LimitReader(r, maxXML+1))
	d.CharsetReader = func(label string, input io.Reader) (io.Reader, error) {
		switch strings.ToLower(label) {
		case "gb2312", "gbk":
			return simplifiedchinese.GBK.NewDecoder().Reader(input), nil
		default:
			return nil, fmt.Errorf("unsupported task encoding %q", label)
		}
	}
	if err = d.Decode(target); err != nil {
		return fmt.Errorf("%s: %w", f.Name, err)
	}
	// Consume EOF to validate trailing data and the ZIP CRC.
	for {
		tok, e := d.Token()
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
		switch v := tok.(type) {
		case xml.Comment, xml.ProcInst:
		case xml.CharData:
			if strings.TrimSpace(string(v)) != "" {
				return fmt.Errorf("trailing XML text")
			}
		default:
			return fmt.Errorf("trailing XML element")
		}
	}
}

func Parse(z *zip.Reader) (*Catalog, error) {
	c := &Catalog{Definitions: make(map[int]Definition)}
	found := false
	for _, f := range z.File {
		if f.Name == "task.xml" {
			if found {
				return nil, fmt.Errorf("duplicate task.xml")
			}
			if err := decode(f, &c.Schedule); err != nil {
				return nil, err
			}
			found = true
			continue
		}
		if !strings.HasSuffix(f.Name, ".xml") {
			continue
		}
		id, err := strconv.Atoi(strings.TrimSuffix(f.Name, ".xml"))
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid task filename %q", f.Name)
		}
		if _, ok := c.Definitions[id]; ok {
			return nil, fmt.Errorf("duplicate task %d", id)
		}
		var task Definition
		if err = decode(f, &task); err != nil {
			return nil, err
		}
		task.ID = id
		c.Definitions[id] = task
	}
	if !found {
		return nil, fmt.Errorf("missing task.xml")
	}
	days := map[int]bool{}
	for _, d := range c.Schedule.Days {
		if d.ID < 1 || d.ID > 31 || days[d.ID] {
			return nil, fmt.Errorf("invalid or duplicate day %d", d.ID)
		}
		days[d.ID] = true
		ids, err := taskIDs(d.Tasks)
		if err != nil {
			return nil, err
		}
		if len(ids) > 6 {
			return nil, fmt.Errorf("day %d exceeds 6 tasks", d.ID)
		}
		for _, id := range ids {
			if _, ok := c.Definitions[id]; !ok {
				c.Warnings = append(c.Warnings, fmt.Sprintf("day %d references missing task %d", d.ID, id))
			}
		}
	}
	sort.Strings(c.Warnings)
	return c, nil
}
func taskIDs(value string) ([]int, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	var ids []int
	seen := map[int]bool{}
	for _, s := range strings.Split(value, ",") {
		id, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || id <= 0 || seen[id] {
			return nil, fmt.Errorf("invalid task list %q", value)
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}
