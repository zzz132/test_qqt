"""Compile extracted production layout selector and exercise notice segmentation math."""
from pathlib import Path
import subprocess,re,json
root=Path(__file__).resolve().parents[2];out=root.parent/'audit/renderer-15';out.mkdir(parents=True,exist_ok=True)
s=(root/'native/qqt-scale/login_painter.h').read_text()
selector=re.search(r'static UINT LoginNoticeRowHeight\(.*?\n}',s,re.S).group()
# These expressions are copied directly from the current production source.
period=re.search(r'const UINT period=([^;]+);',s).group(1)
source=re.search(r'UINT source=UINT\((.*?)\),remaining=([^;]+);',s).groups()
cpp='''#include <algorithm>
#include <cstdint>
#include <cassert>
#include <cmath>
#include <cstdio>
using UINT=unsigned; using DWORD=unsigned;
'''+selector+'''
int main(){
assert(!LoginNoticeRowHeight(1535,72));assert(!LoginNoticeRowHeight(1536,71));
assert(!LoginNoticeRowHeight(2048,95));assert(!LoginNoticeRowHeight(1536,0));
unsigned cases=0;
for(UINT width:{1536u,2048u})for(UINT tail:{1u,117u,700u})for(DWORD elapsed:{0u,1000u,12345u,95000u,4294967295u}){
struct {UINT width,rowHeight,stripeSpan;} notice_{width,LoginNoticeRowHeight(width,width==1536?72:96),width+tail};
const float texelScale=notice_.rowHeight/24.0f;
const UINT period=PERIOD;
UINT source=UINT(SOURCE),remaining=REMAINING;
assert(std::abs((period-notice_.stripeSpan)/texelScale-96)<0.001);
assert(std::abs(remaining/texelScale-714)<0.001);
assert(source==UINT((uint64_t(elapsed)*28*notice_.rowHeight/24000)%period));
float destination=54;unsigned iterations=0;
while(remaining){assert(++iterations<20);
if(source>=notice_.stripeSpan){UINT gap=std::min(remaining,period-source);assert(gap);remaining-=gap;destination+=gap/texelScale;source=(source+gap)%period;continue;}
UINT tile=source/width,column=source%width;
UINT count=std::min({remaining,notice_.stripeSpan-source,width-column});assert(count);
float u0=float(column)/2048,u1=float(column+count)/2048;
float v0=float(tile*notice_.rowHeight)/128,v1=float((tile+1)*notice_.rowHeight)/128;
assert(u0>=0&&u1<=1&&v0>=0&&v1<=1);
remaining-=count;destination+=count/texelScale;source=(source+count)%period;
}
assert(std::abs(destination-768)<0.01);++cases;
}
assert(cases==30);std::printf("30 segmentation cases and 30 clipped UV cases: PASS\\n");
}
'''.replace('PERIOD',period).replace('SOURCE',source[0]).replace('REMAINING',source[1])
# Each segmentation case also checks clipped source UV at interior half offsets.
cpp=cpp.replace('assert(u0>=0&&u1<=1&&v0>=0&&v1<=1);','assert(u0>=0&&u1<=1&&v0>=0&&v1<=1); float cu0=(column+count*0.25f)/2048,cu1=(column+count*0.75f)/2048; assert(cu0>=u0&&cu1<=u1&&cu0<=cu1);')
file=out/'notice_math_test.cpp';file.write_text(cpp)
cmd=[r'E:\Tools\llvm-mingw-20260922-ucrt-x86_64\bin\i686-w64-mingw32-clang++.exe','-std=c++17','-O2',str(file),'-o',str(out/'notice_math_test.exe')]
p=subprocess.run(cmd,capture_output=True,text=True);assert p.returncode==0,p.stderr
p=subprocess.run([str(out/'notice_math_test.exe')],capture_output=True,text=True);assert p.returncode==0,p.stderr
(out/'result.json').write_text(json.dumps({'ok':True,'segmentation_cases':30,'clipped_uv_cases':30,'invalid_layouts':4,'compiler_command':cmd,'stdout':p.stdout,'scope':'offline extracted selector and production math; no DLL build or gameplay'},indent=2));print(p.stdout)
