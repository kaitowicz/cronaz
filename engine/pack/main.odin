// crnz-pack: build a CRNZ1 payload container from a directory.
//
// Usage: crnz-pack <input_dir> <output_file> [--chunk-mb N] [--level N] [--threads N]
package main

import "core:fmt"
import "core:mem"
import "core:os"
import "core:strconv"
import "core:strings"

import "engine:crnz1"

CHUNK_TARGET_DEFAULT :: 32 * 1024 * 1024

die :: proc(msg: string) -> ! {
	fmt.eprintfln("crnz-pack: %s", msg)
	os.exit(1)
}

next_arg :: proc(args: []string, i: ^int) -> string {
	i^ += 1
	if i^ >= len(args) {
		die("missing argument")
	}
	return args[i^]
}

must_u64 :: proc(s: string) -> u64 {
	v, ok := strconv.parse_u64(s)
	if !ok {
		die("bad number")
	}
	return v
}

must_int :: proc(s: string) -> int {
	v, ok := strconv.parse_int(s)
	if !ok {
		die("bad number")
	}
	return v
}



read_file :: proc(path: string, size: i64, allocator: mem.Allocator) -> ([]byte, os.Error) {
	f, err := os.open(path, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer os.close(f)

	data := make([]byte, int(size), allocator)
	off := 0
	for off < len(data) {
		n, err := os.read(f, data[off:])
		if err != nil {
			return data, err
		}
		if n == 0 {
			break
		}
		off += n
	}
	return data[:off], nil
}

main :: proc() {
	args := os.args[1:]
	if len(args) < 2 {
		fmt.eprintfln("usage: crnz-pack <input_dir> <output_file> [--chunk-mb N] [--level N] [--threads N]")
		os.exit(2)
	}

	input_dir := args[0]
	output := args[1]
	chunk_target := CHUNK_TARGET_DEFAULT
	level := 9
	threads := 4

	for i := 2; i < len(args); i += 1 {
		switch args[i] {
		case "--chunk-mb":
			chunk_target = int(must_u64(next_arg(args, &i))) * 1024 * 1024
		case "--level":
			level = must_int(next_arg(args, &i))
		case "--threads":
			threads = must_int(next_arg(args, &i))
		case:
			die(fmt.aprintf("unknown flag: %s", args[i]))
		}
	}

	allocator := context.allocator

	// collect regular files, sorted by relative path for determinism
	Item :: struct {
		rel   : string,
		full  : string,
		size  : i64,
		mode  : u32,
		flags : u32,
	}
	items := make([dynamic]Item, context.temp_allocator)

	input_norm, _ := strings.replace_all(input_dir, `\`, "/")
	input_norm = strings.trim_right(input_norm, "/")

	w := os.walker_create_path(input_dir)
	defer os.walker_destroy(&w)
	for info in os.walker_walk(&w) {
		if path, err := os.walker_error(&w); err != nil {
			fmt.eprintfln("walk error at %s: %v", path, err)
			continue
		}
		if info.type != .Regular {
			continue
		}
		full_norm, _ := strings.replace_all(info.fullpath, `\`, "/")
		rel := strings.trim_left(full_norm, "./")
		if strings.has_prefix(rel, input_norm) {
			rel = strings.trim_left(rel[len(input_norm):], "/")
		}

		rel_c := strings.clone(rel, allocator) or_else panic("oom")
		full_c := strings.clone(info.fullpath, allocator) or_else panic("oom")
		it := Item{rel = rel_c, full = full_c, size = info.size}
		lower := strings.to_lower(it.rel)
		if strings.has_suffix(lower, ".exe") || strings.has_suffix(lower, ".dll") {
			it.flags = crnz1.FILE_FLAG_EXEC
		}
		_ = append(&items, it) or_else panic("oom")
	}

	// sort by rel path (simple insertion sort — file counts are modest)
	for i in 1..<len(items) {
		key := items[i]
		j := i - 1
		for j >= 0 && items[j].rel > key.rel {
			items[j+1] = items[j]
			j -= 1
		}
		items[j+1] = key
	}

	fmt.printfln("crnz-pack: %d files from %s", len(items), input_dir)

	// ---- pass 1: group files into chunks (by uncompressed size) ----
	ChunkWork :: struct {
		files : [dynamic]int, // indices into items
		raw   : [dynamic]byte,
	}
	chunks := make([dynamic]ChunkWork, context.temp_allocator)
	file_chunk := make([]u32, len(items), context.temp_allocator)
	file_chunk_off := make([]u64, len(items), context.temp_allocator)

	for it, idx in items {
		last := len(chunks) - 1
		if len(chunks) == 0 || (len(chunks[last].raw) > 0 && len(chunks[last].raw) + int(it.size) > chunk_target) {
			_ = append(&chunks, ChunkWork{}) or_else panic("oom")
			last = len(chunks) - 1
		}
		c := &chunks[last]
		file_chunk[idx] = u32(last)
		file_chunk_off[idx] = u64(len(c.raw))
		_ = append(&c.files, idx) or_else panic("oom")
		// reserve space; filled in pass 2
		old := len(c.raw)
		resize(&c.raw, old+int(it.size)) or_else panic("oom")
	}
	if len(chunks) == 0 {
		_ = append(&chunks, ChunkWork{}) or_else panic("oom") // keep header math simple; will be dropped below
	}

	// ---- pass 2: read file data + compress each chunk ----
	Blob :: struct {
		data : []byte,
		codec: u32,
		crc  : u32,
	}
	blobs := make([]Blob, len(chunks), allocator)
	total_raw := u64(0)
	total_comp := u64(0)

	// re-fill raw buffers per chunk from files at recorded offsets
	for c, ci in chunks {
		for fi in c.files {
			it := items[fi]
			data, err := read_file(it.full, it.size, allocator)
			if err != nil {
				die(fmt.aprintf("read %s: %v", it.full, err))
			}
			dst := int(file_chunk_off[fi])
			copy(c.raw[dst:], data)
		}
		if len(c.raw) == 0 {
			blobs[ci] = Blob{codec = crnz1.CODEC_STORE, crc = crnz1.crc32(nil)}
			continue
		}

		blob, lerr := crnz1.lzma_compress(c.raw[:], allocator, level, threads)
		use_store := lerr != .None || len(blob) >= len(c.raw)
		if use_store {
			raw_copy := make([]byte, len(c.raw), allocator)
			copy(raw_copy, c.raw[:])
			blobs[ci] = Blob{data = raw_copy, codec = crnz1.CODEC_STORE, crc = crnz1.crc32(c.raw[:])}
		} else {
			blobs[ci] = Blob{data = blob, codec = crnz1.CODEC_LZMA, crc = crnz1.crc32(c.raw[:])}
		}
		total_raw += u64(len(c.raw))
		total_comp += u64(len(blobs[ci].data))
		fmt.printfln("  chunk %d: %d -> %d bytes", ci, len(c.raw), len(blobs[ci].data))
	}

	// drop the synthetic empty chunk if input was empty
	n_chunks := len(chunks)
	if len(items) == 0 {
		n_chunks = 0
	}

	// ---- layout ----
	file_table_len := 0
	for it in items {
		file_table_len += 2 + len(it.rel) + 32
	}
	chunk_table_off := u64(crnz1.HEADER_LEN)
	file_table_off := chunk_table_off + u64(n_chunks)*crnz1.CHUNK_ENTRY_LEN
	data_off := file_table_off + u64(file_table_len)

	// chunk comp offsets
	comp_off := data_off
	chunk_entries := make([]crnz1.Chunk_Entry, n_chunks, allocator)
	for ci in 0..<n_chunks {
		chunk_entries[ci] = crnz1.Chunk_Entry{
			comp_off  = comp_off,
			comp_size = u64(len(blobs[ci].data)),
			raw_size  = u64(len(chunks[ci].raw)),
			codec     = blobs[ci].codec,
			crc32     = blobs[ci].crc,
		}
		comp_off += u64(len(blobs[ci].data))
	}

	// ---- assemble ----
	out := make([]byte, int(comp_off), allocator)
	hdr := crnz1.Header{
		version            = crnz1.VERSION,
		flags              = 1,
		file_count         = u32(len(items)),
		chunk_count        = u32(n_chunks),
		chunk_table_off    = chunk_table_off,
		file_table_off     = file_table_off,
		data_off           = data_off,
		uncompressed_total = total_raw,
		compressed_total   = total_comp,
	}
	wr := crnz1.writer_init(out)
	wr.pos = crnz1.HEADER_LEN
	crnz1.write_header(&wr, hdr)
	for ce in chunk_entries {
		crnz1.put_chunk_entry(&wr, ce)
	}
	for it, idx in items {
		fe := crnz1.File_Entry{
			path      = it.rel,
			chunk     = file_chunk[idx],
			chunk_off = file_chunk_off[idx],
			size      = u64(it.size),
			crc32     = crnz1.crc32(nil), // placeholder, fixed below
			flags     = it.flags,
			mode      = 0o644,
		}
		// file crc requires file bytes; compute during pass 2 would need
		// storing — recompute cheaply from chunk raw? File data is inside
		// chunk raw at chunk_off..+size. We kept c.raw in temp allocator.
		// Find owning chunk raw buffer:
		c := &chunks[int(fe.chunk)]
		fe.crc32 = crnz1.crc32(c.raw[int(fe.chunk_off) : int(fe.chunk_off+fe.size)])
		crnz1.put_file_entry(&wr, fe)
	}
	for ci in 0..<n_chunks {
		crnz1.put_bytes(&wr, blobs[ci].data)
	}

	if err := os.write_entire_file(output, out); err != nil {
		die(fmt.aprintf("write %s: %v", output, err))
	}

	pct := 0.0
	if total_raw > 0 {
		pct = 100.0 * f64(total_comp) / f64(total_raw)
	}
	fmt.printfln("crnz-pack: wrote %s (%d bytes, %d chunks, ratio %.1f%%)",
		output, len(out), n_chunks, pct)
}
