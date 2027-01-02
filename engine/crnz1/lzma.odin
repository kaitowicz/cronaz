package crnz1

import "core:mem"
import endian "core:encoding/endian"

// LZMA chunk codec — LZMA SDK 26.07 via lzma_sdk.c (public domain).
// Blob layout (codec 1), same as .lzma "alone" framing:
//   props u8 | dict_size u32 LE | uncomp_size u64 LE | raw LZMA stream
// The first 5 bytes are exactly the SDK's 5-byte properties block
// (1 props byte + 4 dict_size LE), so props copy straight through.

ALONE_HEADER_LEN :: 13
PROPS_LEN        :: 5

// SizeT is size_t (u64 on our targets); SRes is i32, 0 = SZ_OK.
@(default_calling_convention = "c", private = "file")
foreign _ {
	crnz_lzma_encode :: proc (
		dest           : [^]u8,
		dest_len       : ^u64,
		src            : [^]u8,
		src_len        : u64,
		level          : i32,
		dict_size      : u32,
		num_threads    : i32,
		props_out      : [^]u8,
		props_size_out : ^u64,
	) -> i32 ---

	crnz_lzma_decode :: proc (
		dest     : [^]u8,
		dest_len : ^u64,
		src      : [^]u8,
		src_len  : ^u64,
		prop_data: [^]u8,
		prop_size: u32,
	) -> i32 ---
}

// lzma_compress compresses data and returns the full blob
// (13-byte alone-style header + raw LZMA stream).
@(require_results)
lzma_compress :: proc(data: []byte, allocator: mem.Allocator, level := 9, threads := 1) -> (blob: []byte, err: Error) {
	if len(data) == 0 {
		return blob, .Bad_Layout
	}
	dict := u32(min(len(data), 64*1024*1024))

	// SDK bound: srcLen + srcLen/3 + 128 + 16 is always sufficient.
	cap := len(data) + len(data)/3 + 128 + 16
	tmp := make([]byte, cap, allocator)
	defer delete(tmp, allocator)

	dest_len := u64(cap)
	props_len := u64(PROPS_LEN)
	props: [PROPS_LEN]u8
	src_len := u64(len(data))

	res := crnz_lzma_encode(
		&tmp[0], &dest_len,
		&data[0], src_len,
		i32(level), dict, i32(threads),
		&props[0], &props_len,
	)
	if res != 0 || props_len != PROPS_LEN {
		return blob, .Bad_Layout
	}

	blob = make([]byte, ALONE_HEADER_LEN+int(dest_len), allocator)
	copy(blob[:PROPS_LEN], props[:])
	endian.put_u64(blob[5:], LE, u64(len(data)))
	copy(blob[ALONE_HEADER_LEN:], tmp[:int(dest_len)])
	return
}

// lzma_decompress decodes an LZMA-Alone blob into a fresh raw_size buffer.
@(require_results)
lzma_decompress :: proc(blob: []byte, raw_size: int, allocator: mem.Allocator) -> (out: []byte, err: Error) {
	if len(blob) < ALONE_HEADER_LEN || raw_size <= 0 {
		return out, .Truncated
	}
	out = make([]byte, raw_size, allocator)

	dest_len := u64(raw_size)
	src_len := u64(len(blob) - ALONE_HEADER_LEN)
	res := crnz_lzma_decode(
		&out[0], &dest_len,
		&blob[ALONE_HEADER_LEN], &src_len,
		&blob[0], PROPS_LEN,
	)
	if res != 0 || dest_len != u64(raw_size) {
		delete(out, allocator)
		return nil, .Bad_Layout
	}
	return
}
