package coverage

import (
	"context"
	_ "embed"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"fontlens/internal/codepoints"
)

//go:embed data/gb2312.txt
var gb2312 string

//go:embed data/gbk.txt
var gbk string

//go:embed data/gb18030-2022-1.txt
var gb18030Level1 string

//go:embed data/gb18030-2022-2.txt
var gb18030Level2 string

//go:embed data/gb18030-2022-3.txt
var gb18030Level3 string

//go:embed data/tgh-2013.txt
var tgh string

//go:embed data/tgh-2013-1.txt
var tghLevel1 string

//go:embed data/tgh-2013-2.txt
var tghLevel2 string

//go:embed data/tgh-2013-3.txt
var tghLevel3 string

//go:embed data/big5.txt
var big5 string

//go:embed data/hkscs-2016.txt
var hkscs string

//go:embed data/jis0208-1990.txt
var jis0208 string

//go:embed data/jis0213-2004.txt
var jis0213 string

//go:embed data/ks1001-1992.txt
var ks1001 string

//go:embed data/hangul-syllables.txt
var hangul string

//go:embed data/blocks-17.tsv
var blockData string

type Row struct {
	ID          string
	Name        string
	EnglishName string
	Covered     int
	Total       int
	Missing     int
	Percent     float64
	Pending     bool
}

type Result struct {
	Charsets   []Row
	Blocks     []Row
	Codepoints int
}

type block struct {
	name    string
	members codepoints.Set
	total   int
}

var unicodeBlocks = sync.OnceValue(loadBlocks)

func Analyze(characters codepoints.Set) Result {
	return AnalyzeWith(characters, nil)
}

func AnalyzeWith(characters codepoints.Set, imported []Definition) Result {
	result, _ := AnalyzeWithContext(context.Background(), characters, imported)
	return result
}

func AnalyzeWithContext(ctx context.Context, characters codepoints.Set, imported []Definition) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	charsets, err := builtin(ctx, characters)
	if err != nil {
		return Result{}, err
	}
	result := Result{Charsets: charsets, Codepoints: characters.Count()}
	for _, definition := range imported {
		row, err := measure(ctx, definition.Name, definition.Members, characters)
		if err != nil {
			return Result{}, err
		}
		row.ID = "file:" + definition.Source
		row.EnglishName = definition.EnglishName
		result.Charsets = append(result.Charsets, row)
	}
	blocks := unicodeBlocks()
	result.Blocks = make([]Row, 0, len(blocks))
	for _, group := range blocks {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		row := makeRow(group.name, characters.IntersectionCount(group.members), group.total)
		if group.name == "私用区" {
			row.EnglishName = "Private use"
		}
		result.Blocks = append(result.Blocks, row)
	}
	return result, ctx.Err()
}

func blockPriority(name string) int {
	if strings.HasPrefix(name, "CJK") || name == "Kangxi Radicals" {
		return 0
	}
	if name == "私用区" {
		return 1
	}
	return 2
}

func loadBlocks() []block {
	var groups []block
	private := block{name: "私用区"}
	for _, line := range strings.Split(strings.TrimSpace(blockData), "\n") {
		span, name, ok := strings.Cut(line, ";")
		if !ok {
			continue
		}
		startText, endText, ok := strings.Cut(span, "..")
		if !ok {
			continue
		}
		start, _ := strconv.ParseUint(startText, 16, 32)
		end, _ := strconv.ParseUint(endText, 16, 32)
		group := block{name: strings.TrimSpace(name)}
		for point := rune(start); point <= rune(end); point++ {
			target := &group
			if unicode.Is(unicode.Co, point) {
				target = &private
			} else if unicode.Is(unicode.Cn, point) || unicode.Is(unicode.Cs, point) {
				continue
			}
			target.total++
			last := len(target.members) - 1
			if last >= 0 && target.members[last].Last+1 == point {
				target.members[last].Last = point
			} else {
				target.members = append(target.members, codepoints.Range{First: point, Last: point})
			}
		}
		if group.total > 0 {
			groups = append(groups, group)
		}
	}
	groups = append(groups, private)
	slices.SortStableFunc(groups, func(left, right block) int {
		return blockPriority(left.name) - blockPriority(right.name)
	})
	return groups
}

func Builtin(characters codepoints.Set) []Row {
	rows, _ := builtin(context.Background(), characters)
	return rows
}

type builtinSet struct {
	id, chinese, english string
	members              codepoints.Set
	total                int
}

var builtinSets = sync.OnceValue(func() []builtinSet {
	definitions := [...]struct{ id, chinese, english, members string }{
		{"gb2312", "GB2312 汉字集", "GB2312 Han characters", gb2312},
		{"gbk", "GBK 汉字集", "GBK Han characters", gbk},
		{"big5", "Big5 字符集（Python 3.12 映射）", "Big5 character set (Python 3.12 mapping)", big5},
		{"gb18030-1", "GB18030-2022 级别 1（汉字及部首）", "GB18030-2022 Level 1 (Han characters and radicals)", gb18030Level1},
		{"gb18030-2", "GB18030-2022 级别 2（汉字及部首）", "GB18030-2022 Level 2 (Han characters and radicals)", gb18030Level2},
		{"gb18030-3", "GB18030-2022 级别 3（2024 修订）", "GB18030-2022 Level 3 (2024 amendment)", gb18030Level3},
		{"tgh", "通用规范汉字表（2013，全部）", "Table of General Standard Chinese Characters (2013, all levels)", tgh},
		{"tgh-1", "通用规范汉字表（2013，一级）", "Table of General Standard Chinese Characters (2013, Level 1)", tghLevel1},
		{"tgh-2", "通用规范汉字表（2013，二级）", "Table of General Standard Chinese Characters (2013, Level 2)", tghLevel2},
		{"tgh-3", "通用规范汉字表（2013，三级）", "Table of General Standard Chinese Characters (2013, Level 3)", tghLevel3},
		{"hkscs", "HKSCS-2016 增补字符集", "Hong Kong Supplementary Character Set (HKSCS-2016)", hkscs},
		{"jis0208", "日文 JIS X 0208:1990", "Japanese JIS X 0208:1990", jis0208},
		{"jis0213", "日文 JIS X 0213:2004", "Japanese JIS X 0213:2004", jis0213},
		{"ks1001", "韩文 KS X 1001:1992", "Korean KS X 1001:1992", ks1001},
		{"hangul", "韩文音节（Unicode 17.0）", "Hangul syllables (Unicode 17.0)", hangul},
	}
	sets := make([]builtinSet, 0, len(definitions))
	var previousLevel codepoints.Set
	for _, definition := range definitions {
		members := []rune(definition.members)
		total := len(members)
		if definition.id == "tgh" {
			members = nil
		} else if strings.HasPrefix(definition.id, "gb18030-") {
			full := codepoints.New(members)
			members = slices.DeleteFunc(members, previousLevel.Contains)
			previousLevel = full
		}
		sets = append(sets, builtinSet{definition.id, definition.chinese, definition.english, codepoints.New(members), total})
	}
	return sets
})

func builtin(ctx context.Context, characters codepoints.Set) ([]Row, error) {
	definitions := builtinSets()
	rows := make([]Row, 0, len(definitions))
	gbCovered, tghCovered, tghIndex := 0, 0, 0
	for _, definition := range definitions {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		covered := characters.IntersectionCount(definition.members)
		switch {
		case definition.id == "tgh":
			tghIndex = len(rows)
		case strings.HasPrefix(definition.id, "gb18030-"):
			gbCovered += covered
			covered = gbCovered
		case strings.HasPrefix(definition.id, "tgh-"):
			tghCovered += covered
		}
		row := makeRow(definition.chinese, covered, definition.total)
		row.ID = definition.id
		row.EnglishName = definition.english
		rows = append(rows, row)
	}
	summary := &rows[tghIndex]
	summary.Covered = tghCovered
	summary.Missing = summary.Total - tghCovered
	summary.Percent = float64(tghCovered) * 100 / float64(summary.Total)
	return rows, ctx.Err()
}

func measure(ctx context.Context, name, members string, characters codepoints.Set) (Row, error) {
	row := Row{Name: name}
	for _, r := range members {
		if row.Total&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return Row{}, err
			}
		}
		row.Total++
		if characters.Contains(r) {
			row.Covered++
		}
	}
	return makeRow(row.Name, row.Covered, row.Total), ctx.Err()
}

func makeRow(name string, covered, total int) Row {
	return Row{Name: name, Covered: covered, Total: total, Missing: total - covered, Percent: float64(covered) * 100 / float64(total)}
}
