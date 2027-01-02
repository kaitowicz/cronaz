// crnz-unpack: extract a CRNZ1 payload container to a directory.
//
// Usage: crnz-unpack <payload.crnz> <out_dir>
//
// v1 decodes chunks sequentially; the format already supports parallel
// decode (chunks are independent) — wire in workers later.
package main


import "core:fmt"
import "core:mem"
import "core:os"
import "core:strings"

import "engine:crnz1"

die :: proc(msg: string) -> ! {
	fmt.eprintfln("crnz-unpack: %s", msg)
	os.exit(1)
}

safe_join :: proc(outdir, rel: string) -> string {
	// defense in depth: entries are already validated by the packer,
	// but never trust the container blindly.
	r, _ := strings.replace_all(rel, `\`, "/")
	if strings.has_prefix(r, "/") || strings.contains(r, "..") {
		die(fmt.aprintf("unsafe path in payload: %s", r))
	}
	return fmt.aprintf("%s/%s", outdir, r)
}

main :: proc() {
	args := os.args[1:]
	if len(args) != 2 {
		fmt.eprintfln("usage: crnz-unpack <payload> <out_dir>")
		os.exit(2)
	}
	input, outdir := args[0], args[1]
	allocator := context.allocator

	data, err := os.read_entire_file_from_path(input, allocator)
	if err != nil {
		die(fmt.aprintf("read %s: %v", input, err))
	}
	defer delete(data, allocator)

	h, herr := crnz1.parse_header(data)
	if herr != .None {
		die(fmt.aprintf("bad header: %v", herr))
	}
	chunks, cerr := crnz1.read_chunk_table(data, h, allocator)
	if cerr != .None {
		die("bad chunk table")
	}
	files, ferr := crnz1.read_file_table(data, h, allocator)
	if ferr != .None {
		die("bad file table")
	}
	defer delete(chunks, allocator)
	defer delete(files, allocator)

	fmt.printfln("crnz-unpack: %d files, %d chunks -> %s", h.file_count, h.chunk_count, outdir)

	// decode chunk i, write all files belonging to it, free
	for ci in 0..<h.chunk_count {
		ce := chunks[ci]
		blob := data[int(ce.comp_off) : int(ce.comp_off+ce.comp_size)]

		raw: []byte
		rerr: crnz1.Error
		switch ce.codec {
		case crnz1.CODEC_STORE:
			raw = make([]byte, int(ce.raw_size), allocator)
			copy(raw, blob)
		case crnz1.CODEC_LZMA:
			raw, rerr = crnz1.lzma_decompress(blob, int(ce.raw_size), allocator)
		case:
			die(fmt.aprintf("unknown codec %d in chunk %d", ce.codec, ci))
		}
		if rerr != .None {
			die(fmt.aprintf("decode chunk %d: %v", ci, rerr))
		}

		if crc := crnz1.crc32(raw); crc != ce.crc32 {
			die(fmt.aprintf("chunk %d crc mismatch: got %08x want %08x", ci, crc, ce.crc32))
		}

		written := 0
		for fi in 0..<h.file_count {
			fe := files[fi]
			if fe.chunk != u32(ci) {
				continue
			}
			start := int(fe.chunk_off)
			end := start + int(fe.size)
			if end > len(raw) {
				die(fmt.aprintf("file %s out of chunk bounds", fe.path))
			}
			fdata := raw[start:end]
			if crc := crnz1.crc32(fdata); crc != fe.crc32 {
				die(fmt.aprintf("file %s crc mismatch", fe.path))
			}
			outpath := safe_join(outdir, fe.path)
			slash := strings.last_index_byte(outpath, '/')
			if slash >= 0 {
				dir := outpath[:slash]
				if err := os.make_directory_all(dir); err != nil {
					die(fmt.aprintf("mkdir %s: %v", dir, err))
				}
			}
			if err := os.write_entire_file_from_bytes(outpath, fdata); err != nil {
				die(fmt.aprintf("write %s: %v", outpath, err))
			}
			written += 1
		}
		delete(raw, allocator)
		fmt.printfln("  chunk %d/%d: %d files", ci+1, h.chunk_count, written)
	}
	fmt.printfln("crnz-unpack: done")
}
