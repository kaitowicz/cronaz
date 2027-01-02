# CRNZ1 — cronaz payload format

Self-contained binary container for installer payloads. All multi-byte
integers are **little-endian**. No alignment padding — readers must
`memcpy`/decode fields at arbitrary offsets.

Design goals:

- One file, appendable to the end of a PE stub (overlay) or standalone.
- Chunked payload: each chunk is independently compressed → parallel
  decompression, bounded RAM, per-chunk progress.
- Codec-agnostic: `codec` field allows LZMA now, others later.
- Uncompressed fallback: incompressible chunks are stored raw.

## Layout

```
[HEADER 128B]
[CHUNK TABLE  chunk_count × 32B]
[FILE TABLE   file_count variable entries]
[CHUNK DATA   chunk blobs back-to-back]
```

Tables may appear in any order; offsets are absolute from file start.

## Header (fixed 128 bytes)

| off | size | field            | description                        |
|-----|------|------------------|------------------------------------|
| 0   | 4    | magic            | `"CRNZ"`                           |
| 4   | 2    | version          | `1`                                |
| 6   | 2    | header_len       | `128`                              |
| 8   | 4    | flags            | bit0: chunked (always 1 in v1)     |
| 12  | 4    | file_count       | number of file entries             |
| 16  | 4    | chunk_count      | number of chunk entries            |
| 20  | 4    | reserved         | must be 0                          |
| 24  | 8    | chunk_table_off  | absolute offset                    |
| 32  | 8    | file_table_off   | absolute offset                    |
| 40  | 8    | data_off         | offset of first chunk blob         |
| 48  | 8    | uncompressed_total | sum of all chunk raw_size        |
| 56  | 8    | compressed_total   | sum of all chunk comp_size       |
| 64  | 64   | reserved         | must be 0                          |

## Chunk entry (32 bytes, at `chunk_table_off + i*32`)

| off | size | field     | description                                  |
|-----|------|-----------|----------------------------------------------|
| 0   | 8    | comp_off  | absolute offset of blob in file             |
| 8   | 8    | comp_size | blob size in bytes (incl. codec header)     |
| 16  | 8    | raw_size  | decompressed size                            |
| 24  | 4    | codec     | `0` = store (raw), `1` = LZMA-Alone          |
| 28  | 4    | crc32     | CRC-32 (IEEE) of **decompressed** data      |

Invariant: `raw_size > 0` for every chunk; last chunk may be smaller.

## File entry (variable, at `file_table_off`)

```
path_len   u16    byte length of path (UTF-8, '/' separators, relative,
                  no leading '/', no '..' — enforced by packer)
path       u8[]   path bytes
chunk_idx  u32    index into chunk table
chunk_off  u64    offset within that chunk's decompressed data
size        u64   file size in bytes
crc32       u32   CRC-32 (IEEE) of file contents
flags       u32   bit0: executable, bit1: read-only, bit2: hidden
mode        u32   unix permission bits (informational on Windows)
```

Entry size = `34 + path_len` (2-byte length + path + 32 bytes of fields).

Invariants:

- A file never spans chunks. Packer assigns files to chunks greedily:
  file goes into current chunk if it fits, otherwise starts a new chunk.
- `chunk_off + size <= chunk.raw_size` for the referenced chunk.
- Chunks contain file data back-to-back in file-table order (files in
  the same chunk are contiguous in the decompressed stream).

## Chunk blob — codec 0 (store)

Raw bytes, exactly `raw_size` of them. `comp_size == raw_size`.

## Chunk blob — codec 1 (LZMA-Alone)

Standard `.lzma` "alone" stream (LZMA SDK format):

```
props        u8    (lc + lp*9 + pb*45)
dict_size    u32   little-endian
uncomp_size  u64   little-endian; 0xFFFFFFFFFFFFFFFF = unknown
                (we always write the real raw_size here)
data         ...  raw LZMA range-coded stream
```

`comp_size` covers props+dict+size+data. Dictionary size is chosen by
the packer (recommended: `min(raw_size, 32 MiB)`); decoder allocates
`min(dict_size, raw_size)`.

Encoder settings used by cronaz packer (v1): `lc=3, lp=0, pb=2`,
`mode=normal`, `mf=bt4`, `nice_len=273`, depth auto.

## Integrity

- Per-chunk CRC-32 over decompressed chunk data.
- Per-file CRC-32 over file contents.
- Unpacker should verify chunk CRC before writing files from it, and
  file CRC after write (or during streamed write).

## Example walk-through

100 files, ~40 MB total, chunk target 32 MiB → likely 2 chunks.

1. Read header (128 B), get `chunk_table_off`, `file_table_off`, counts.
2. Read chunk table → offsets/sizes/codecs/crcs.
3. For each chunk (parallel): seek `comp_off`, read `comp_size`,
   decompress to `raw_size` buffer (or verify CRC if stored), then
   write each file whose `chunk_idx` matches, at `chunk_off..+size`.
4. Verify file CRCs during write.
