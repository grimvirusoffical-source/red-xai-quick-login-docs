/* D2 archive path sanitization. Pure string logic, shared by extract and preview on every platform. */
#include "rsx.h"
#include <cstring>
#include <string>
namespace rsx {
int arch_sanitize(const char *raw, std::string *out){
    if(!raw||!*raw) return RSX_E_FORMAT;
    if(raw[0]=='/' || (raw[0]=='\\' ) || (raw[1]==':' && ((raw[0]>='A'&&raw[0]<='Z')||(raw[0]>='a'&&raw[0]<='z'))))
        return RSX_E_FORMAT;                                              /* absolute / drive */
    std::string s; size_t depth=0;
    for(const char *p=raw; *p; ){
        while(*p=='/') p++;
        if(!*p) break;
        const char *q=p; while(*q && *q!='/') q++;
        size_t n=q-p;
        if(n==1 && p[0]=='.'){ p=q; continue; }
        if(n==2 && p[0]=='.' && p[1]=='.') return RSX_E_FORMAT;         /* .. */
        /* Windows reserved device names */
        auto is_dev=[&](const char *a,size_t n)->bool{
            static const char* N[]={"CON","PRN","AUX","NUL","COM1","COM2","COM3","COM4","LPT1","LPT2","LPT3",nullptr};
            for(int i=0;N[i];i++){ size_t L=strlen(N[i]); if(n==L||(n>L&&a[L]=='.')){ bool ok=true;
                for(size_t k=0;k<L;k++){ char c=a[k]; if(c>='a'&&c<='z') c-=32; if(c!=N[i][k]){ok=false;break;} }
                if(ok) return true; } }
            return false; };
        if(is_dev(p,n)) return RSX_E_FORMAT;
        if(!s.empty()) s.push_back('/');
        s.append(p,n); depth++;
        p=q;
    }
    if(s.empty() || s.size()>4096) return RSX_E_FORMAT;
    *out=s; return RSX_OK;
}
} // namespace rsx
