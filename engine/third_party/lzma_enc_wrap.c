/* LZMA encode+decode build for the CRNZ1 packer.
 * Public domain (Igor Pavlov LZMA SDK 26.07). */
#include "lzma-sdk-c/Alloc.c"
#include "lzma-sdk-c/CpuArch.c"
#include "lzma-sdk-c/LzmaDec.c"
#include "lzma-sdk-c/LzmaEnc.c"
#include "lzma-sdk-c/LzFind.c"
#include "lzma-sdk-c/LzFindMt.c"
#include "lzma-sdk-c/LzFindOpt.c"
#include "lzma-sdk-c/Sort.c"
#include "lzma-sdk-c/Threads.c"

/* One-shot encode. props_out receives the 5-byte LZMA properties block.
 * dest must be large enough (LZMA_COMPRESSED_SIZE bound); caller passes
 * a buffer of srcLen + srcLen/3 + 128 + 16 which is always sufficient. */
SRes crnz_lzma_encode(Byte *dest, SizeT *destLen, const Byte *src, SizeT srcLen,
    int level, unsigned dictSize, int numThreads,
    Byte *props_out, SizeT *props_size_out)
{
  CLzmaEncProps props;
  LzmaEncProps_Init(&props);
  props.level = level;
  props.dictSize = dictSize;
  props.lc = 3;
  props.lp = 0;
  props.pb = 2;
  props.algo = 1;      /* normal */
  props.fb = 273;      /* max nice_len */
  props.btMode = 1;    /* binary tree */
  props.numThreads = numThreads;
  props.writeEndMark = 0;

  return LzmaEncode(dest, destLen, src, srcLen, &props,
      props_out, props_size_out, 0, NULL, &g_Alloc, &g_Alloc);
}

/* One-shot decode: prop_data is the 5-byte LZMA properties block
 * (1 props byte + 4 dict_size LE), src is the raw range-coded stream.
 * dest_len must equal the known decompressed size on entry. */
SRes crnz_lzma_decode(Byte *dest, SizeT *destLen,
    const Byte *src, SizeT *srcLen,
    const Byte *propData, unsigned propSize)
{
  ELzmaStatus status;
  return LzmaDecode(dest, destLen, src, srcLen,
      propData, propSize, LZMA_FINISH_ANY, &status, &g_Alloc);
}
