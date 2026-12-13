// Decoder (C++ port of the FROZEN v2.2 reference decode path).
#pragma once
#include <cstddef>
#include <cstdint>
#include <vector>
#include "rsx_image_exp.h"
namespace rsx { namespace img {
struct Unsupported {};
enum { RSXI_DEC_E_PARAM = -3, RSXI_DEC_E_FAIL = RSX_E_ECC, RSXI_DEC_E_NOHEADER = RSXI_E_NOHEADER, RSXI_DEC_E_UNSUPPORTED = RSXI_E_UNSUPPORTED };
const int RSXI_DEC_WORK_BUDGET = 2000000;   // header attempts + alignment scores per call (DoS bound)
int decode_rgb(const uint8_t *rgb, int H, int W, std::vector<uint8_t> &out);
}}
