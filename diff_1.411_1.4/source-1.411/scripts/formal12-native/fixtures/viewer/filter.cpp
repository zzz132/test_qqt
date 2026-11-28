#include "compat.h"
#include <map>
#include <cstdio>
struct Fake {std::map<D3DTEXTURESTAGESTATETYPE,DWORD> states;int failed;bool injected=false;
 HRESULT SetTextureStageState(DWORD,D3DTEXTURESTAGESTATETYPE k,DWORD v){if(!injected&&int(k)==failed){injected=true;return E_FAIL;}states[k]=v;return S_OK;}};
static void Apply(Fake* device,DWORD filter){
        const HRESULT minimum = device->SetTextureStageState(0, D3DTSS_MINFILTER, filter);
        const HRESULT magnification = device->SetTextureStageState(0, D3DTSS_MAGFILTER, filter);
        const HRESULT mipmap = device->SetTextureStageState(0, D3DTSS_MIPFILTER, D3DTEXF_NONE);
        const HRESULT addressU = device->SetTextureStageState(0, D3DTSS_ADDRESSU, D3DTADDRESS_CLAMP);
        const HRESULT addressV = device->SetTextureStageState(0, D3DTSS_ADDRESSV, D3DTADDRESS_CLAMP);
        if (FAILED(minimum) || FAILED(magnification) || FAILED(mipmap) ||
            FAILED(addressU) || FAILED(addressV)) {
            device->SetTextureStageState(0, D3DTSS_MINFILTER, D3DTEXF_POINT);
            device->SetTextureStageState(0, D3DTSS_MAGFILTER, D3DTEXF_POINT);
        }
}
int main(){unsigned checks=0,fail=0;const int keys[]{-1,D3DTSS_MINFILTER,D3DTSS_MAGFILTER,D3DTSS_MIPFILTER,D3DTSS_ADDRESSU,D3DTSS_ADDRESSV};
for(DWORD filter:{DWORD(D3DTEXF_POINT),DWORD(D3DTEXF_LINEAR)})for(int key:keys){Fake f{{},key,false};Apply(&f,filter);DWORD want=key<0?filter:DWORD(D3DTEXF_POINT);
for(auto which:{D3DTSS_MINFILTER,D3DTSS_MAGFILTER}){++checks;if(f.states[which]!=want)++fail;}++checks;if((key<0)==f.injected)++fail;}
std::printf("SUMMARY checks=%u fail=%u actual_exact_fragment=1 combinations=12\n",checks,fail);return fail?23:0;}
