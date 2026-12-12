package fonts

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"fontlens/internal/codepoints"
	"fontlens/internal/localize"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
	webfont "github.com/tdewolff/font"
)

type NameRecord struct {
	ID          uint16
	Platform    uint16
	Encoding    uint16
	Language    uint16
	LanguageTag string
	Value       string
	Decoded     bool
	DecodeError error
}

type Table struct {
	Tag      string
	Size     int
	Offset   uint32
	Checksum uint32
}

type Axis struct {
	Tag     string
	Name    string
	Minimum float32
	Default float32
	Maximum float32
}

type NamedInstance struct {
	Name        string
	Coordinates map[string]float32
}

type Entry struct {
	Path        string
	Size        int64
	Modified    int64
	Index       int
	Count       int
	Format      string
	FullName    string
	NameMissing bool `json:",omitempty"`
	Family      string
	FamilyNames []string
	ListName    string
}

func (f Entry) ID() string { return fmt.Sprintf("%s#%d", strings.ToLower(f.Path), f.Index) }

func (f Entry) DisplayName() string {
	if f.ListName != "" {
		return f.ListName
	}
	if f.FullName != "" {
		return f.FullName
	}
	return filepath.Base(f.Path)
}

func (f Entry) Equal(other Entry) bool {
	return f.Path == other.Path && f.Size == other.Size && f.Modified == other.Modified &&
		f.Index == other.Index && f.Count == other.Count && f.Format == other.Format && f.NameMissing == other.NameMissing &&
		f.FullName == other.FullName && f.Family == other.Family && f.ListName == other.ListName &&
		slices.Equal(f.FamilyNames, other.FamilyNames)
}

type Face struct {
	Entry
	Subfamily  string
	PostScript string
	Names      []NameRecord
	Tables     []Table
	Glyphs     uint16
	Cmap       string
	Characters codepoints.Set
	Axes       []Axis
	Instances  []NamedInstance
	Properties []Property
}

func (f Face) HasUnicodeCmap() bool { return f.Cmap != "" }

func DecodeWebFont(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodeWebFont(ctx, path, data)
}

func decodeWebFont(ctx context.Context, path string, data []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.EqualFold(filepath.Ext(path), ".woff2") {
		return webfont.ParseWOFF2(data)
	}
	return webfont.ParseWOFF(data)
}

func Read(path string) ([]Face, error) {
	return read(context.Background(), path, -1, false)
}

func ReadIndex(path string) ([]Entry, error) {
	return ReadIndexContext(context.Background(), path)
}

func ReadIndexContext(ctx context.Context, path string) ([]Entry, error) {
	faces, err := read(ctx, path, -1, true)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, len(faces))
	for i, face := range faces {
		entries[i] = face.Entry
	}
	return entries, nil
}

func ReadFace(path string, index int) (Face, error) {
	return ReadFaceContext(context.Background(), path, index)
}

func ReadFaceContext(ctx context.Context, path string, index int) (Face, error) {
	if index < 0 {
		return Face{}, fmt.Errorf("face index %d is out of range", index)
	}
	faces, err := read(ctx, path, index, false)
	if err != nil {
		return Face{}, err
	}
	return faces[0], nil
}

type contextReader struct {
	opentype.Resource
	ctx context.Context
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Resource.Read(p)
}

func (r contextReader) ReadAt(p []byte, offset int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Resource.ReadAt(p, offset)
}

func read(ctx context.Context, path string, selected int, indexOnly bool) ([]Face, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	var loaders []*opentype.Loader
	var directorySource opentype.Resource = contextReader{Resource: file, ctx: ctx}
	directorySize := info.Size()
	if strings.EqualFold(filepath.Ext(path), ".woff2") || strings.EqualFold(filepath.Ext(path), ".woff") {
		data, readErr := io.ReadAll(directorySource)
		if readErr != nil {
			return nil, readErr
		}
		sfnt, decodeErr := decodeWebFont(ctx, path, data)
		if decodeErr != nil {
			return nil, decodeErr
		}
		reader := contextReader{Resource: bytes.NewReader(sfnt), ctx: ctx}
		directorySource = reader
		directorySize = int64(len(sfnt))
		loaders, err = opentype.NewLoaders(reader)
	} else {
		loaders, err = opentype.NewLoaders(directorySource)
	}
	if err != nil {
		return nil, err
	}
	if selected >= len(loaders) {
		return nil, fmt.Errorf("face index %d is out of range", selected)
	}
	capacity := len(loaders)
	if selected >= 0 {
		capacity = 1
	}
	result := make([]Face, 0, capacity)
	for index, loader := range loaders {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if selected >= 0 && index != selected {
			continue
		}
		face := Face{Entry: Entry{Path: path, Size: info.Size(), Modified: info.ModTime().UnixNano(), Index: index, Count: len(loaders), Format: strings.ToUpper(strings.TrimPrefix(filepath.Ext(path), "."))}}
		var names []NameRecord
		if data, readErr := loader.RawTable(opentype.MustNewTag("name")); readErr == nil {
			names = readNames(data)
			face.FullName = preferredName(names, 4)
			face.Family = preferredName(names, 1)
			face.FamilyNames = familyNames(names)
			face.ListName = displayFamilyName(names, face.Family)
		}
		if face.FullName == "" {
			face.NameMissing = true
			filename := filepath.Base(path)
			if face.ListName == "" {
				face.ListName = filename
			}
			face.FullName = fmt.Sprintf("名称未提供 · %s · 面 %d", filename, index+1)
		}
		if indexOnly {
			result = append(result, face)
			continue
		}
		directory, directoryErr := readTableDirectory(directorySource, index)
		if directoryErr != nil {
			return nil, fmt.Errorf("face %d directory: %w", index, directoryErr)
		}
		for _, tag := range loader.Tables() {
			record, exists := directory[tag.String()]
			if !exists {
				return nil, fmt.Errorf("face %d table %s missing from directory", index, tag)
			}
			if uint64(record.Offset)+uint64(record.Size) > uint64(directorySize) {
				return nil, fmt.Errorf("face %d table %s exceeds file size", index, tag)
			}
			face.Tables = append(face.Tables, record)
		}
		face.Properties = readProperties(loader)
		face.Names = names
		face.Subfamily = preferredName(names, 2)
		face.PostScript = preferredName(names, 6)
		if data, readErr := loader.RawTable(opentype.MustNewTag("maxp")); readErr == nil {
			if maxp, _, parseErr := tables.ParseMaxp(data); parseErr == nil {
				face.Glyphs = maxp.NumGlyphs
			}
		}
		if data, readErr := loader.RawTable(opentype.MustNewTag("cmap")); readErr == nil {
			face.Characters, face.Cmap, err = readCmap(data)
			if err != nil {
				return nil, fmt.Errorf("face %d cmap: %w", index, err)
			}
		}
		if data, readErr := loader.RawTable(opentype.MustNewTag("fvar")); readErr == nil {
			face.Axes, face.Instances = readVariations(data, face.Names)
		}
		result = append(result, face)
	}
	return result, ctx.Err()
}

func readTableDirectory(source io.ReaderAt, faceIndex int) (map[string]Table, error) {
	header := make([]byte, 12)
	if _, err := source.ReadAt(header, 0); err != nil {
		return nil, err
	}
	offset := int64(0)
	if string(header[:4]) == "ttcf" {
		count := binary.BigEndian.Uint32(header[8:12])
		if faceIndex < 0 || uint32(faceIndex) >= count {
			return nil, fmt.Errorf("collection face %d is out of range", faceIndex)
		}
		entry := make([]byte, 4)
		if _, err := source.ReadAt(entry, 12+int64(faceIndex)*4); err != nil {
			return nil, err
		}
		offset = int64(binary.BigEndian.Uint32(entry))
		if _, err := source.ReadAt(header, offset); err != nil {
			return nil, err
		}
	}
	count := int(binary.BigEndian.Uint16(header[4:6]))
	if count > 4096 {
		return nil, fmt.Errorf("too many font tables: %d", count)
	}
	records := make([]byte, count*16)
	if _, err := source.ReadAt(records, offset+12); err != nil {
		return nil, err
	}
	result := make(map[string]Table, count)
	for i := 0; i < count; i++ {
		record := records[i*16:]
		tag := string(record[:4])
		result[tag] = Table{
			Tag: tag, Checksum: binary.BigEndian.Uint32(record[4:8]),
			Offset: binary.BigEndian.Uint32(record[8:12]), Size: int(binary.BigEndian.Uint32(record[12:16])),
		}
	}
	return result, nil
}

func readVariations(data []byte, names []NameRecord) ([]Axis, []NamedInstance) {
	if len(data) < 16 {
		return nil, nil
	}
	start := int(binary.BigEndian.Uint16(data[4:6]))
	axisCount := int(binary.BigEndian.Uint16(data[8:10]))
	axisSize := int(binary.BigEndian.Uint16(data[10:12]))
	instanceCount := int(binary.BigEndian.Uint16(data[12:14]))
	instanceSize := int(binary.BigEndian.Uint16(data[14:16]))
	if axisSize < 20 || axisCount > 64 || instanceCount > 1024 || start > len(data) || axisCount*axisSize > len(data)-start || instanceSize < axisCount*4+4 {
		return nil, nil
	}
	axes := make([]Axis, 0, axisCount)
	fixed := func(raw []byte) float32 { return float32(int32(binary.BigEndian.Uint32(raw))) / 65536 }
	for i := 0; i < axisCount; i++ {
		record := data[start+i*axisSize:]
		tag := string(record[:4])
		axes = append(axes, Axis{
			Tag: tag, Name: preferredName(names, binary.BigEndian.Uint16(record[18:20])),
			Minimum: fixed(record[4:8]), Default: fixed(record[8:12]), Maximum: fixed(record[12:16]),
		})
	}
	instances := make([]NamedInstance, 0, instanceCount)
	start += axisCount * axisSize
	for i := 0; i < instanceCount && start+instanceSize <= len(data); i++ {
		record := data[start : start+instanceSize]
		instance := NamedInstance{Name: preferredName(names, binary.BigEndian.Uint16(record[:2])), Coordinates: make(map[string]float32)}
		for axis := range axes {
			instance.Coordinates[axes[axis].Tag] = fixed(record[4+axis*4:])
		}
		instances = append(instances, instance)
		start += instanceSize
	}
	return axes, instances
}

func ReadRawTable(path string, faceIndex int, tag string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var resource opentype.Resource = file
	if strings.EqualFold(filepath.Ext(path), ".woff2") || strings.EqualFold(filepath.Ext(path), ".woff") {
		data, decodeErr := DecodeWebFont(context.Background(), path)
		if decodeErr != nil {
			return nil, decodeErr
		}
		resource = bytes.NewReader(data)
	}
	loaders, err := opentype.NewLoaders(resource)
	if err != nil {
		return nil, err
	}
	if faceIndex < 0 || faceIndex >= len(loaders) {
		return nil, fmt.Errorf("face index %d is out of range", faceIndex)
	}
	return loaders[faceIndex].RawTable(opentype.MustNewTag(tag))
}

const TablePageSize = 256

var ErrFontChanged = localize.Errorf("字体文件已更改，请刷新列表", "The font file has changed. Refresh the font list.")

type TablePages struct {
	face     Entry
	table    Table
	unpacked []byte
}

func (face Entry) openCurrentFile() (*os.File, error) {
	file, err := os.Open(face.Path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && (info.Size() != face.Size || info.ModTime().UnixNano() != face.Modified) {
		err = ErrFontChanged
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func OpenTablePages(face Entry, table Table) (*TablePages, error) {
	pages := &TablePages{face: face, table: table}
	if face.Format == "WOFF" || face.Format == "WOFF2" {
		file, err := face.openCurrentFile()
		if err != nil {
			return nil, err
		}
		defer file.Close()
		data, err := io.ReadAll(file)
		if err != nil {
			return nil, err
		}
		decoded, err := decodeWebFont(context.Background(), face.Path, data)
		if err != nil {
			return nil, err
		}
		end := int64(table.Offset) + int64(table.Size)
		if end > int64(len(decoded)) {
			return nil, localize.Errorf("表 %s 超出字体数据范围", "Table %s extends past the font data", table.Tag)
		}
		pages.unpacked = decoded[table.Offset:end]
		if len(pages.unpacked) < len(decoded)/2 {
			pages.unpacked = bytes.Clone(pages.unpacked)
		}
	}
	return pages, nil
}

func (pages *TablePages) ReadPage(page int) ([]byte, error) {
	if page < 0 || page > max(0, pages.table.Size-1)/TablePageSize {
		return nil, localize.Errorf("页码超出表 %s 的范围", "Page number out of range for table %s", pages.table.Tag)
	}
	start := page * TablePageSize
	end := min(start+TablePageSize, pages.table.Size)
	if pages.unpacked != nil {
		return pages.unpacked[start:end], nil
	}
	file, err := pages.face.openCurrentFile()
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data := make([]byte, end-start)
	_, err = file.ReadAt(data, int64(pages.table.Offset)+int64(start))
	return data, err
}

func readNames(data []byte) []NameRecord {
	if len(data) < 6 {
		return nil
	}
	format := binary.BigEndian.Uint16(data[:2])
	count := int(binary.BigEndian.Uint16(data[2:4]))
	base := int(binary.BigEndian.Uint16(data[4:6]))
	var languageTags []string
	if format == 1 && 6+count*12+2 <= len(data) {
		start := 6 + count*12
		tagCount := int(binary.BigEndian.Uint16(data[start:]))
		start += 2
		for i := 0; i < tagCount && start+4 <= len(data); i++ {
			length := int(binary.BigEndian.Uint16(data[start:]))
			offset := base + int(binary.BigEndian.Uint16(data[start+2:]))
			start += 4
			if length%2 != 0 || offset > len(data) || length > len(data)-offset {
				languageTags = append(languageTags, "")
				continue
			}
			units := make([]uint16, length/2)
			for j := range units {
				units[j] = binary.BigEndian.Uint16(data[offset+j*2:])
			}
			languageTags = append(languageTags, string(utf16.Decode(units)))
		}
	}
	result := make([]NameRecord, 0, count)
	for i := 0; i < count && 6+(i+1)*12 <= len(data); i++ {
		record := data[6+i*12:]
		start := base + int(binary.BigEndian.Uint16(record[10:12]))
		length := int(binary.BigEndian.Uint16(record[8:10]))
		name := NameRecord{
			Platform: binary.BigEndian.Uint16(record[0:2]),
			Encoding: binary.BigEndian.Uint16(record[2:4]),
			Language: binary.BigEndian.Uint16(record[4:6]),
			ID:       binary.BigEndian.Uint16(record[6:8]),
		}
		if name.Language >= 0x8000 && int(name.Language-0x8000) < len(languageTags) {
			name.LanguageTag = languageTags[name.Language-0x8000]
		}
		if start > len(data) || length > len(data)-start {
			name.DecodeError = localize.Errorf("解析失败 · 字符串偏移或长度超出 name 表", "Decode failed · String offset or length extends past the name table")
			result = append(result, name)
			continue
		}
		raw := data[start : start+length]
		name.Value, name.Decoded = decodeName(raw, name)
		if !name.Decoded {
			name.DecodeError = localize.Errorf("解析失败 · 原始字节 % X", "Decode failed · Raw bytes % X", raw)
		}
		result = append(result, name)
	}
	return result
}

func preferredName(records []NameRecord, id uint16) string {
	best, score := "", -1
	for _, record := range records {
		if record.ID != id || !record.Decoded || strings.TrimSpace(record.Value) == "" || shadowedName(record, records) {
			continue
		}
		n := 0
		switch {
		case record.Platform == 3 && record.Language == 0x0804 ||
			strings.EqualFold(record.LanguageTag, "zh-CN") || strings.EqualFold(record.LanguageTag, "zh-Hans") ||
			strings.HasPrefix(strings.ToLower(record.LanguageTag), "zh-hans-"):
			n = 4
		case record.Platform == 3 && record.Language == 0x0409:
			n = 3
		case record.Platform == 1 && record.Language == 0:
			n = 2
		default:
			n = 1
		}
		if id == 1 && (strings.EqualFold(record.LanguageTag, "en") ||
			strings.HasPrefix(strings.ToLower(record.LanguageTag), "en-") ||
			record.Platform == 3 && record.Language < 0x8000 && record.Language&0x03FF == 0x0009 ||
			record.Platform == 1 && record.Language == 0) {
			n += 4
		}
		if n > score {
			best, score = record.Value, n
		}
	}
	return best
}

var cmapPreference = [][2]uint16{{3, 10}, {0, 6}, {0, 4}, {3, 1}, {0, 3}, {0, 2}, {0, 1}, {0, 0}}

func LookupGlyph(path string, faceIndex int, character rune) (uint16, error) {
	data, err := ReadRawTable(path, faceIndex, "cmap")
	if err != nil {
		return 0, err
	}
	table, _, err := tables.ParseCmap(data)
	if err != nil {
		return 0, err
	}
	for _, wanted := range cmapPreference {
		for _, record := range table.Records {
			if uint16(record.PlatformID) != wanted[0] || uint16(record.EncodingID) != wanted[1] {
				continue
			}
			mapping, _, processErr := font.ProcessCmap(tables.Cmap{Records: []tables.EncodingRecord{record}}, tables.FPNone)
			if processErr != nil {
				return 0, processErr
			}
			if mapping == nil {
				continue
			}
			glyph, ok := mapping.Lookup(character)
			if !ok || glyph == 0 {
				return 0, nil
			}
			return uint16(glyph), nil
		}
	}
	return 0, nil
}

func GlyphMetrics(path string, faceIndex int, glyph uint16) (uint16, int16, error) {
	hhea, err := ReadRawTable(path, faceIndex, "hhea")
	if err != nil {
		return 0, 0, err
	}
	hmtx, err := ReadRawTable(path, faceIndex, "hmtx")
	if err != nil {
		return 0, 0, err
	}
	if len(hhea) < 36 {
		return 0, 0, localize.Errorf("hhea 表长度不足", "hhea table is too short")
	}
	count := int(binary.BigEndian.Uint16(hhea[34:36]))
	if count == 0 || len(hmtx) < count*4 {
		return 0, 0, localize.Errorf("hmtx 表长度不足", "hmtx table is too short")
	}
	advance := binary.BigEndian.Uint16(hmtx[min(int(glyph), count-1)*4:])
	bearingOffset := int(glyph)*4 + 2
	if int(glyph) >= count {
		bearingOffset = count*4 + (int(glyph)-count)*2
	}
	if len(hmtx) < bearingOffset+2 {
		return 0, 0, localize.Errorf("字形 %d 超出 hmtx 表范围", "Glyph %d is outside the hmtx table", glyph)
	}
	return advance, int16(binary.BigEndian.Uint16(hmtx[bearingOffset:])), nil
}

func readCmap(data []byte) (codepoints.Set, string, error) {
	table, _, err := tables.ParseCmap(data)
	if err != nil {
		return nil, "", err
	}
	for _, wanted := range cmapPreference {
		for _, record := range table.Records {
			if uint16(record.PlatformID) != wanted[0] || uint16(record.EncodingID) != wanted[1] {
				continue
			}
			one := tables.Cmap{Records: []tables.EncodingRecord{record}}
			mapping, _, processErr := font.ProcessCmap(one, tables.FPNone)
			if processErr != nil {
				return nil, "", processErr
			}
			if mapping == nil {
				continue
			}
			var chars []rune
			iter := mapping.Iter()
			for iter.Next() {
				r, glyph := iter.Char()
				if glyph != 0 && utf8.ValidRune(r) && !(r >= 0xD800 && r <= 0xDFFF) {
					chars = append(chars, r)
				}
			}
			return codepoints.New(chars), fmt.Sprintf("(%d, %d)", wanted[0], wanted[1]), nil
		}
	}
	return nil, "", nil
}

func WalkFiles(ctx context.Context, root string, files func([]string), enterDirectory func(string) bool, report func(string, error)) error {
	paths := make([]string, 0, 128)
	flush := func() {
		if len(paths) > 0 && ctx.Err() == nil {
			files(paths)
			paths = paths[:0]
		}
	}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || entry.IsDir() {
			flush()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				report(path, err)
			} else if !enterDirectory(path) {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".ttf" && ext != ".otf" && ext != ".ttc" && ext != ".otc" && ext != ".woff" && ext != ".woff2" {
			return nil
		}
		paths = append(paths, path)
		if len(paths) == cap(paths) {
			flush()
		}
		return nil
	})
	if err != nil {
		return err
	}
	flush()
	return ctx.Err()
}
