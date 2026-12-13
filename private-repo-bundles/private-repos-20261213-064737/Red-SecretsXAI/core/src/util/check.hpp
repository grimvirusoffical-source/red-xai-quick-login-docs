#pragma once
#include <cstddef>
#include <cstdint>
#include <limits>
namespace rsx {

inline bool add_ok(size_t a, size_t b, size_t *out){
    if(a > std::numeric_limits<size_t>::max() - b) return false;
    *out = a + b; return true;
}
inline bool mul_ok(size_t a, size_t b, size_t *out){
    if(a == 0 || b == 0){ *out = 0; return true; }
    if(a > std::numeric_limits<size_t>::max() / b) return false;
    *out = a * b; return true;
}
/* a + b + c with overflow check */
inline bool add3_ok(size_t a, size_t b, size_t c, size_t *out){
    size_t t; if(!add_ok(a,b,&t)) return false; return add_ok(t,c,out);
}

} // namespace rsx
