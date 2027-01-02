// Package crnz1 implements the CRNZ1 installer payload container format.
// See docs/crnz1-format.md for the specification.
package crnz1

import "core:fmt"
import "core:mem"
import endian "core:encoding/endian"

MAGIC        :: "CRNZ"
VERSION      :: 1
HEADER_LEN   :: 128
CHUNK_ENTRY_LEN :: 32

CODEC_STORE :: 0
CODEC_LZMA  :: 1

LE :: endian.Byte_Order.Little

Header :: struct {
	version      : u16,
	flags        : u32,
	file_count   : u32,
	chunk_count  : u32,
	chunk_table_off : u64,
	file_table_off  : u64,
	data_off     : u64,
	uncompressed_total : u64,
	compressed_total   : u64,
}

Chunk_Entry :: struct {
	comp_off  : u64,
	comp_size : u64,
	raw_size  : u64,
	codec     : u32,
	crc32     : u32,
}

File_Entry :: struct {
	path    : string,
	chunk   : u32,
	chunk_off : u64,
	size    : u64,
	crc32   : u32,
	flags   : u32,
	mode    : u32,
}

FILE_FLAG_EXEC     :: u32(1) << 0
FILE_FLAG_READONLY :: u32(1) << 1
FILE_FLAG_HIDDEN   :: u32(1) << 2

Error :: enum {
	None,
	Bad_Magic,
	Bad_Version,
	Truncated,
	Bad_Layout,
	Crc_Mismatch,
}

@(private)
get_u16 :: proc(b: []byte, off: int) -> u16 {
	v, _ := endian.get_u16(b[off:], LE)
	return v
}

@(private)
get_u32 :: proc(b: []byte, off: int) -> u32 {
	v, _ := endian.get_u32(b[off:], LE)
	return v
}

@(private)
get_u64 :: proc(b: []byte, off: int) -> u64 {
	v, _ := endian.get_u64(b[off:], LE)
	return v
}

// parse_header decodes the fixed 128-byte header at the start of data.
@(require_results)
parse_header :: proc(data: []byte) -> (h: Header, err: Error) {
	if len(data) < HEADER_LEN {
		return h, .Truncated
	}
	if string(data[:4]) != MAGIC {
		return h, .Bad_Magic
	}
	h.version = get_u16(data, 4)
	if h.version != VERSION {
		return h, .Bad_Version
	}
	h.flags           = get_u32(data, 8)
	h.file_count      = get_u32(data, 12)
	h.chunk_count     = get_u32(data, 16)
	h.chunk_table_off = get_u64(data, 24)
	h.file_table_off  = get_u64(data, 32)
	h.data_off        = get_u64(data, 40)
	h.uncompressed_total = get_u64(data, 48)
	h.compressed_total   = get_u64(data, 56)

	// sanity: tables must lie inside the file
	if u64(len(data)) < h.chunk_table_off + u64(h.chunk_count)*CHUNK_ENTRY_LEN {
		return h, .Bad_Layout
	}
	return
}

@(require_results)
read_chunk_table :: proc(data: []byte, h: Header, allocator: mem.Allocator) -> (chunks: []Chunk_Entry, err: Error) {
	chunks = make([]Chunk_Entry, h.chunk_count, allocator)
	for i in 0..<h.chunk_count {
		off := int(h.chunk_table_off) + int(i)*CHUNK_ENTRY_LEN
		if off+CHUNK_ENTRY_LEN > len(data) {
			return chunks, .Truncated
		}
		chunks[i] = Chunk_Entry{
			comp_off  = get_u64(data, off),
			comp_size = get_u64(data, off+8),
			raw_size  = get_u64(data, off+16),
			codec     = get_u32(data, off+24),
			crc32     = get_u32(data, off+28),
		}
	}
	return
}

// read_file_table decodes the variable-length file entries.
// Paths are borrowed slices of data; clone if they must outlive it.
@(require_results)
read_file_table :: proc(data: []byte, h: Header, allocator: mem.Allocator) -> (files: []File_Entry, err: Error) {
	files = make([]File_Entry, h.file_count, allocator)
	off := int(h.file_table_off)
	for i in 0..<h.file_count {
		if off+2 > len(data) {
			return files, .Truncated
		}
		path_len := int(get_u16(data, off))
		off += 2
		if off+path_len+32 > len(data) {
			return files, .Truncated
		}
		path := string(data[off : off+path_len])
		off += path_len
		files[i] = File_Entry{
			path      = path,
			chunk     = get_u32(data, off),
			chunk_off = get_u64(data, off+4),
			size      = get_u64(data, off+12),
			crc32     = get_u32(data, off+20),
			flags     = get_u32(data, off+24),
			mode      = get_u32(data, off+28),
		}
		off += 32
	}
	return
}

// crc32_ieee computes CRC-32 (IEEE 802.3, poly 0xEDB88320), matching
// what zlib/PKZIP produce.
@(private)
crc_table: [256]u32

@(init)
crc_init :: proc "contextless" () {
	for i in 0..<256 {
		c := u32(i)
		for _ in 0..<8 {
			if c & 1 != 0 {
				c = (c >> 1) ~ 0xEDB88320
			} else {
				c >>= 1
			}
		}
		crc_table[i] = c
	}
}

@(require_results)
crc32 :: proc(data: []byte, seed := u32(0)) -> u32 {
	crc := ~seed
	for b in data {
		crc = crc_table[byte(crc) ~ b] ~ (crc >> 8)
	}
	return ~crc
}

// Writer is a cursor over a preallocated output buffer.
Writer :: struct {
	buf: []byte,
	pos: int,
}

writer_init :: proc(buf: []byte) -> Writer {
	return Writer{buf = buf}
}

put_bytes :: proc(w: ^Writer, data: []byte) {
	copy(w.buf[w.pos:], data)
	w.pos += len(data)
}

@(private)
put_u8 :: proc(w: ^Writer, v: u8) {
	w.buf[w.pos] = v
	w.pos += 1
}

@(private)
put_u16 :: proc(w: ^Writer, v: u16) {
	endian.put_u16(w.buf[w.pos:], LE, v)
	w.pos += 2
}

@(private)
put_u32 :: proc(w: ^Writer, v: u32) {
	endian.put_u32(w.buf[w.pos:], LE, v)
	w.pos += 4
}

@(private)
put_u64 :: proc(w: ^Writer, v: u64) {
	endian.put_u64(w.buf[w.pos:], LE, v)
	w.pos += 8
}

@(private)
put_u64_n :: proc(w: ^Writer, v: u64, size: int) {
	tmp: [8]u8
	endian.put_u64(tmp[:], LE, v)
	put_bytes(w, tmp[:size])
}

// write_header fills the fixed 128-byte header at offset 0.
write_header :: proc(w: ^Writer, h: Header) {
	for i in 0..<HEADER_LEN {
		w.buf[i] = 0
	}
	copy(w.buf[:4], MAGIC)
	put_u16_at(w.buf, 4, h.version)
	put_u32_at(w.buf, 8, h.flags)
	put_u32_at(w.buf, 12, h.file_count)
	put_u32_at(w.buf, 16, h.chunk_count)
	put_u64_at(w.buf, 24, h.chunk_table_off)
	put_u64_at(w.buf, 32, h.file_table_off)
	put_u64_at(w.buf, 40, h.data_off)
	put_u64_at(w.buf, 48, h.uncompressed_total)
	put_u64_at(w.buf, 56, h.compressed_total)
}

@(private)
put_u16_at :: proc(buf: []byte, off: int, v: u16) {
	endian.put_u16(buf[off:], LE, v)
}

@(private)
put_u32_at :: proc(buf: []byte, off: int, v: u32) {
	endian.put_u32(buf[off:], LE, v)
}

@(private)
put_u64_at :: proc(buf: []byte, off: int, v: u64) {
	endian.put_u64(buf[off:], LE, v)
}

// put_chunk_entry writes one 32-byte chunk entry at the cursor.
put_chunk_entry :: proc(w: ^Writer, c: Chunk_Entry) {
	put_u64(w, c.comp_off)
	put_u64(w, c.comp_size)
	put_u64(w, c.raw_size)
	put_u32(w, c.codec)
	put_u32(w, c.crc32)
}

// put_file_entry writes one variable-length file entry at the cursor.
put_file_entry :: proc(w: ^Writer, f: File_Entry) {
	path_len := len(f.path)
	put_u16(w, u16(path_len))
	for i in 0..<path_len {
		put_u8(w, f.path[i])
	}
	put_u64_n(w, u64(f.chunk), 4)
	put_u64_n(w, f.chunk_off, 8)
	put_u64_n(w, f.size, 8)
	put_u64_n(w, u64(f.crc32), 4)
	put_u64_n(w, u64(f.flags), 4)
	put_u64_n(w, u64(f.mode), 4)
}
