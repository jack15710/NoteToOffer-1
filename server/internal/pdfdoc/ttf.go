// ttf.go — 极简 TrueType 解析 + 子集化（r117）。
//
// 目的：把 Noto Sans SC 这类 CJK 字体嵌入 PDF（CIDFontType2 + Identity-H）。
// 只保留 PDF 必需的 6 张表：head/hhea/maxp/hmtx/loca/glyf；
// 复合字形（composite）会递归带上依赖字形并重映射 GID。
package pdfdoc

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
)

type ttfTable struct {
	off, length uint32
}

type ttfFont struct {
	data        []byte
	tables      map[string]ttfTable
	unitsPerEm  uint16
	locFormat   int16
	numGlyphs   uint16
	numHMetrics uint16
	loca        []uint32
	advances    []int16 // per glyph advance
	cmap4       []cmap4Seg
	cmap12      []cmap12Group
}

type cmap4Seg struct {
	start, end uint16
	delta      int16
	rangeOff   uint16
	rangeAddr  uint32 // 绝对偏移（rangeOff>0 时使用）
}

type cmap12Group struct {
	start, end, gid uint32
}

// loadTTF 从磁盘读取并解析字体（一次性；进程内复用）。
func loadTTF(path string) (*ttfFont, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	f := &ttfFont{data: data, tables: map[string]ttfTable{}}
	if len(data) < 12 {
		return nil, errors.New("ttf: too short")
	}
	numTables := int(binary.BigEndian.Uint16(data[4:6]))
	for i := 0; i < numTables; i++ {
		off := 12 + i*16
		if off+16 > len(data) {
			return nil, errors.New("ttf: bad table directory")
		}
		tag := string(data[off : off+4])
		o := binary.BigEndian.Uint32(data[off+8 : off+12])
		l := binary.BigEndian.Uint32(data[off+12 : off+16])
		if int(o+l) > len(data) {
			return nil, fmt.Errorf("ttf: table %s out of range", tag)
		}
		f.tables[tag] = ttfTable{off: o, length: l}
	}
	// head
	if h, ok := f.tables["head"]; ok {
		f.unitsPerEm = binary.BigEndian.Uint16(data[h.off+18 : h.off+20])
		f.locFormat = int16(binary.BigEndian.Uint16(data[h.off+50 : h.off+52]))
	}
	// maxp
	if m, ok := f.tables["maxp"]; ok {
		f.numGlyphs = binary.BigEndian.Uint16(data[m.off+4 : m.off+6])
	}
	// hhea
	if h, ok := f.tables["hhea"]; ok {
		f.numHMetrics = binary.BigEndian.Uint16(data[h.off+34 : h.off+36])
	}
	// loca
	if l, ok := f.tables["loca"]; ok {
		n := int(f.numGlyphs) + 1
		f.loca = make([]uint32, n)
		if f.locFormat == 0 {
			for i := 0; i < n; i++ {
				f.loca[i] = uint32(binary.BigEndian.Uint16(data[l.off+uint32(i*2):])) * 2
			}
		} else {
			for i := 0; i < n; i++ {
				f.loca[i] = binary.BigEndian.Uint32(data[l.off+uint32(i*4):])
			}
		}
	}
	// hmtx
	if hm, ok := f.tables["hmtx"]; ok {
		f.advances = make([]int16, f.numGlyphs)
		var last int16
		for i := 0; i < int(f.numGlyphs); i++ {
			if i < int(f.numHMetrics) {
				off := hm.off + uint32(i*4)
				if int(off+2) > len(data) {
					break
				}
				last = int16(binary.BigEndian.Uint16(data[off:]))
			}
			f.advances[i] = last
		}
	}
	if err := f.parseCmap(); err != nil {
		return nil, err
	}
	return f, nil
}

func (f *ttfFont) parseCmap() error {
	c, ok := f.tables["cmap"]
	if !ok {
		return errors.New("ttf: no cmap")
	}
	data := f.data
	n := int(binary.BigEndian.Uint16(data[c.off+2 : c.off+4]))
	for i := 0; i < n; i++ {
		rec := c.off + 4 + uint32(i*8)
		platform := binary.BigEndian.Uint16(data[rec : rec+2])
		enc := binary.BigEndian.Uint16(data[rec+2 : rec+4])
		sub := c.off + binary.BigEndian.Uint32(data[rec+4:rec+8])
		format := binary.BigEndian.Uint16(data[sub : sub+2])
		if platform == 3 && (enc == 1 || enc == 10) {
			switch format {
			case 4:
				f.parseCmap4(sub + 2)
			case 12:
				f.parseCmap12(sub + 2)
			}
		}
	}
	if len(f.cmap4) == 0 && len(f.cmap12) == 0 {
		return errors.New("ttf: empty cmap")
	}
	return nil
}

func (f *ttfFont) parseCmap4(p uint32) {
	d := f.data
	if int(p+12) > len(d) {
		return
	}
	segX2 := binary.BigEndian.Uint16(d[p+4 : p+6])
	seg := int(segX2 / 2)
	ends := p + 12
	starts := ends + uint32(segX2) + 2
	deltas := starts + uint32(segX2)
	rangeOffs := deltas + uint32(segX2)
	for i := 0; i < seg; i++ {
		if int(ends+uint32(i*2)+2) > len(d) || int(rangeOffs+uint32(i*2)+2) > len(d) {
			break
		}
		segStart := binary.BigEndian.Uint16(d[starts+uint32(i*2):])
		segEnd := binary.BigEndian.Uint16(d[ends+uint32(i*2):])
		if segStart == 0xFFFF || segEnd < segStart {
			continue
		}
		seg := cmap4Seg{
			start:    segStart,
			end:      segEnd,
			delta:    int16(binary.BigEndian.Uint16(d[deltas+uint32(i*2):])),
			rangeOff: binary.BigEndian.Uint16(d[rangeOffs+uint32(i*2):]),
		}
		if seg.rangeOff != 0 {
			seg.rangeAddr = rangeOffs + uint32(i*2) + uint32(seg.rangeOff)
		}
		f.cmap4 = append(f.cmap4, seg)
	}
}

func (f *ttfFont) parseCmap12(p uint32) {
	d := f.data
	if int(p+14) > len(d) {
		return
	}
	nGroups := binary.BigEndian.Uint32(d[p+10 : p+14])
	for i := uint32(0); i < nGroups; i++ {
		off := p + 14 + i*12
		if int(off+12) > len(d) {
			break
		}
		f.cmap12 = append(f.cmap12, cmap12Group{
			start: binary.BigEndian.Uint32(d[off : off+4]),
			end:   binary.BigEndian.Uint32(d[off+4 : off+8]),
			gid:   binary.BigEndian.Uint32(d[off+8 : off+12]),
		})
	}
}

// lookupCmap GID 查找（format 12 优先，其次 format 4）。
func (f *ttfFont) lookupCmap(r rune) uint16 {
	cp := uint32(r)
	// format 12：分组有序，二分
	lo, hi := 0, len(f.cmap12)-1
	for lo <= hi {
		mid := (lo + hi) / 2
		g := f.cmap12[mid]
		if cp < g.start {
			hi = mid - 1
		} else if cp > g.end {
			lo = mid + 1
		} else {
			return uint16(g.gid + (cp - g.start))
		}
	}
	// format 4
	if r > 0xFFFF {
		return 0
	}
	c16 := uint16(r)
	for _, seg := range f.cmap4 {
		if c16 < seg.start || c16 > seg.end {
			continue
		}
		if seg.rangeOff == 0 {
			return uint16(int32(c16) + int32(seg.delta))
		}
		addr := seg.rangeAddr + 2*uint32(c16-seg.start)
		if int(addr+2) > len(f.data) {
			return 0
		}
		g := binary.BigEndian.Uint16(f.data[addr:])
		if g == 0 {
			return 0
		}
		return uint16(int32(g) + int32(seg.delta))
	}
	return 0
}

// glyphData 返回某 GID 的 glyf 原始字节。
func (f *ttfFont) glyphData(gid uint16) []byte {
	if int(gid)+1 >= len(f.loca) {
		return nil
	}
	g := f.tables["glyf"]
	start := f.loca[gid]
	end := f.loca[gid+1]
	if start >= end || g.off+end > uint32(len(f.data)) {
		return nil
	}
	return f.data[g.off+start : g.off+end]
}

// glyphWidth1000 返回千分之一 em 的 advance。
func (f *ttfFont) glyphWidth1000(gid uint16) int {
	if int(gid) >= len(f.advances) || f.unitsPerEm == 0 {
		return 1000
	}
	return int(f.advances[gid]) * 1000 / int(f.unitsPerEm)
}

// glyphForRune rune → GID（找不到返回 0）。
func (f *ttfFont) glyphForRune(r rune) uint16 { return f.lookupCmap(r) }

// subset 生成子集字体；返回子集字节、oldGID→newGID 映射、used 列表。
// used: 需要保留的 old GID 集合（会递归补上复合字形的组件）。
func (f *ttfFont) subset(used map[uint16]bool) ([]byte, map[uint16]uint16, []uint16, error) {
	// 递归补齐复合字形依赖
	queue := make([]uint16, 0, len(used))
	for g := range used {
		queue = append(queue, g)
	}
	for len(queue) > 0 {
		g := queue[0]
		queue = queue[1:]
		if used[g] {
			// 已标记；仅当首次处理时展开
		}
		data := f.glyphData(g)
		if len(data) < 10 {
			continue
		}
		nc := int16(binary.BigEndian.Uint16(data[0:2]))
		if nc >= 0 {
			continue
		}
		// composite：解析组件 GID
		p := 10
		for {
			if p+4 > len(data) {
				break
			}
			flags := binary.BigEndian.Uint16(data[p : p+2])
			comp := binary.BigEndian.Uint16(data[p+2 : p+4])
			p += 4
			if !used[comp] {
				used[comp] = true
				queue = append(queue, comp)
			}
			if flags&0x0001 != 0 { // ARG_1_AND_2_ARE_WORDS
				p += 4
			} else {
				p += 2
			}
			if flags&0x0008 != 0 {
				p += 2
			} else if flags&0x0040 != 0 {
				p += 4
			} else if flags&0x0080 != 0 {
				p += 8
			}
			if flags&0x0020 == 0 { // MORE_COMPONENTS
				break
			}
		}
	}
	order := make([]uint16, 0, len(used))
	for g := range used {
		order = append(order, g)
	}
	sort.Slice(order, func(i, j int) bool { return order[i] < order[j] })
	old2new := make(map[uint16]uint16, len(order))
	for i, g := range order {
		old2new[g] = uint16(i)
	}
	// 新 glyf + loca（长格式）
	var glyf bytes.Buffer
	loca := make([]uint32, len(order)+1)
	for i, old := range order {
		// 先对齐再记 loca，否则 loca 指向填充 0，字形头无效（整段中文不显示）。
		for glyf.Len()%4 != 0 {
			glyf.WriteByte(0)
		}
		loca[i] = uint32(glyf.Len())
		data := append([]byte{}, f.glyphData(old)...)
		if len(data) >= 10 {
			nc := int16(binary.BigEndian.Uint16(data[0:2]))
			if nc < 0 {
				// 重写组件 GID
				p := 10
				for {
					if p+4 > len(data) {
						break
					}
					flags := binary.BigEndian.Uint16(data[p : p+2])
					comp := binary.BigEndian.Uint16(data[p+2 : p+4])
					if ng, ok := old2new[comp]; ok {
						binary.BigEndian.PutUint16(data[p+2:p+4], ng)
					}
					p += 4
					if flags&0x0001 != 0 {
						p += 4
					} else {
						p += 2
					}
					if flags&0x0008 != 0 {
						p += 2
					} else if flags&0x0040 != 0 {
						p += 4
					} else if flags&0x0080 != 0 {
						p += 8
					}
					if flags&0x0020 == 0 {
						break
					}
				}
			}
		}
		glyf.Write(data)
	}
	loca[len(order)] = uint32(glyf.Len())

	// 表：head/hhea/maxp/hmtx/loca/glyf
	head := append([]byte{}, f.tableBytes("head")...)
	if len(head) >= 52 {
		binary.BigEndian.PutUint16(head[50:52], 1) // indexToLocFormat = long
		// checkSumAdjustment 置 0（PDF 阅读器不校验）
		for i := 8; i < 12; i++ {
			head[i] = 0
		}
	}
	hhea := append([]byte{}, f.tableBytes("hhea")...)
	if len(hhea) >= 36 {
		binary.BigEndian.PutUint16(hhea[34:36], uint16(len(order))) // numberOfHMetrics
	}
	maxp := append([]byte{}, f.tableBytes("maxp")...)
	if len(maxp) >= 6 {
		binary.BigEndian.PutUint16(maxp[4:6], uint16(len(order)))
	}
	// hmtx：每个字形 4 字节（advance + lsb=0）
	var hmtx bytes.Buffer
	for _, old := range order {
		var adv uint16
		if int(old) < len(f.advances) {
			adv = uint16(f.advances[old])
		}
		_ = binary.Write(&hmtx, binary.BigEndian, adv)
		_ = binary.Write(&hmtx, binary.BigEndian, int16(0))
	}
	locaBytes := make([]byte, (len(order)+1)*4)
	for i, v := range loca {
		binary.BigEndian.PutUint32(locaBytes[i*4:], v)
	}
	out, err := buildSFNT(map[string][]byte{
		"head": head, "hhea": hhea, "maxp": maxp, "hmtx": hmtx.Bytes(),
		"loca": locaBytes, "glyf": glyf.Bytes(),
	})
	if err != nil {
		return nil, nil, nil, err
	}
	return out, old2new, order, nil
}

func (f *ttfFont) tableBytes(tag string) []byte {
	t, ok := f.tables[tag]
	if !ok {
		return nil
	}
	return f.data[t.off : t.off+t.length]
}

// buildSFNT 组装最小 sfnt（表按 tag 排序、4 字节对齐、含 checksum）。
func buildSFNT(tables map[string][]byte) ([]byte, error) {
	tags := make([]string, 0, len(tables))
	for t := range tables {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	n := len(tags)
	header := make([]byte, 12)
	binary.BigEndian.PutUint32(header[0:4], 0x00010000)
	binary.BigEndian.PutUint16(header[4:6], uint16(n))
	// searchRange = maxPow2(n)*16
	pow := 1
	for pow*2 <= n {
		pow *= 2
	}
	binary.BigEndian.PutUint16(header[6:8], uint16(pow*16))
	binary.BigEndian.PutUint16(header[8:10], uint16(log2(pow)))
	binary.BigEndian.PutUint16(header[10:12], uint16(n*16-pow*16))

	offset := 12 + n*16
	dir := make([]byte, n*16)
	body := bytes.Buffer{}
	offsets := make([]uint32, n)
	for i, tag := range tags {
		data := tables[tag]
		offsets[i] = uint32(offset + body.Len())
		copy(dir[i*16:i*16+4], tag)
		binary.BigEndian.PutUint32(dir[i*16+4:i*16+8], tableChecksum(data))
		binary.BigEndian.PutUint32(dir[i*16+8:i*16+12], offsets[i])
		binary.BigEndian.PutUint32(dir[i*16+12:i*16+16], uint32(len(data)))
		body.Write(data)
		for body.Len()%4 != 0 {
			body.WriteByte(0)
		}
	}
	out := append(header, dir...)
	out = append(out, body.Bytes()...)
	// head checkSumAdjustment = 0xB1B0AFBA - checksum(entire font)
	if hi, ok := findTableOffset(tags, offsets, "head"); ok {
		sum := tableChecksum(out)
		binary.BigEndian.PutUint32(out[hi+8:hi+12], 0xB1B0AFBA-sum)
	}
	return out, nil
}

func findTableOffset(tags []string, offsets []uint32, tag string) (int, bool) {
	for i, t := range tags {
		if t == tag {
			return int(offsets[i]), true
		}
	}
	return 0, false
}

func tableChecksum(data []byte) uint32 {
	var sum uint32
	for i := 0; i+4 <= len(data); i += 4 {
		sum += binary.BigEndian.Uint32(data[i : i+4])
	}
	if rem := len(data) % 4; rem != 0 {
		var last [4]byte
		copy(last[:], data[len(data)-rem:])
		sum += binary.BigEndian.Uint32(last[:])
	}
	return sum
}

func log2(n int) int {
	c := 0
	for n > 1 {
		n >>= 1
		c++
	}
	return c
}

// zlibBytes 压缩（PDF FlateDecode 用）。
func zlibBytes(b []byte) []byte {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	_, _ = w.Write(b)
	_ = w.Close()
	return buf.Bytes()
}

// embeddedCJK 一份 PDF 里嵌入的 CJK 字体数据。
type embeddedCJK struct {
	fontFile  []byte // 子集 TTF（Flate 压缩）
	cidToGID  []byte // CID→GID 流（Flate 压缩）
	toUnicode []byte // ToUnicode CMap（未压缩）
	widths    []glyphWidth
	maxCID    uint16
	baseFont  string
}

type glyphWidth struct {
	gid uint16
	w   int
}

// buildEmbeddedCJK 对本次文档用到的字形做子集，生成 PDF 需要的全部数据。
func buildEmbeddedCJK(used map[uint16]bool, gidRune map[uint16]rune) *embeddedCJK {
	subset, old2new, order, err := cjkFont.subset(used)
	if err != nil || len(subset) == 0 {
		return nil
	}
	maxOld := uint16(0)
	for old := range used {
		if old > maxOld {
			maxOld = old
		}
	}
	c2g := make([]byte, 2*(int(maxOld)+1))
	for old, ng := range old2new {
		c2g[int(old)*2] = byte(ng >> 8)
		c2g[int(old)*2+1] = byte(ng)
	}
	widths := make([]glyphWidth, 0, len(order))
	for _, old := range order {
		widths = append(widths, glyphWidth{gid: old, w: cjkFont.glyphWidth1000(old)})
	}
	return &embeddedCJK{
		fontFile:  zlibBytes(subset),
		cidToGID:  zlibBytes(c2g),
		toUnicode: buildGIDToUnicode(gidRune),
		widths:    widths,
		maxCID:    maxOld,
		baseFont:  "NotoSansSC",
	}
}

// buildGIDToUnicode 生成 GID→Unicode 的 ToUnicode CMap（bfchar，每 100 个一组）。
func buildGIDToUnicode(gidRune map[uint16]rune) []byte {
	gids := make([]int, 0, len(gidRune))
	for g := range gidRune {
		gids = append(gids, int(g))
	}
	sort.Ints(gids)
	var b bytes.Buffer
	b.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n")
	b.WriteString("/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n")
	b.WriteString("/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n")
	b.WriteString("1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")
	for i := 0; i < len(gids); i += 100 {
		end := i + 100
		if end > len(gids) {
			end = len(gids)
		}
		fmt.Fprintf(&b, "%d beginbfchar\n", end-i)
		for _, g := range gids[i:end] {
			r := gidRune[uint16(g)]
			fmt.Fprintf(&b, "<%04X> <%04X>\n", g, uint16(r))
		}
		b.WriteString("endbfchar\n")
	}
	b.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	return b.Bytes()
}

// widthArray 生成 /W 数组内容（不含外层方括号）。
func (e *embeddedCJK) widthArray() string {
	var b strings.Builder
	for _, gw := range e.widths {
		fmt.Fprintf(&b, "%d [%d] ", gw.gid, gw.w)
	}
	return strings.TrimSpace(b.String())
}
