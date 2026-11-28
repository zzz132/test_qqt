// Read-only, actual HD sidecar preparation benchmark. It measures CPU/file
// preparation only; these figures are not gameplay FPS or successful Present.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <cstdio>
#include <cstdint>
#include <cstring>
#include "third_party/d3d8.h"
static void ScaleLog(const char*,...) {}
#include "hd_image_adapter.h"

static uint64_t Now() {LARGE_INTEGER value{};QueryPerformanceCounter(&value);return uint64_t(value.QuadPart);}
int wmain(int argc,wchar_t** argv) {
    if(argc!=2) {fputs("Usage: hd-pixel-cache-bench <res/qqt-hd folder>\n",stderr);return 2;}
    const std::wstring root=argv[1];
    std::vector<unsigned char> index;
    if(!QqtHD::ReadFile(root+L"\\index.bin",index,QqtHD::kHdIndexReadLimit) ||
       index.size()<12 || std::memcmp(index.data(),"QQTHDIM1",8))return 3;
    DWORD count=0;std::memcpy(&count,index.data()+8,4);
    if(!count || count>QqtHD::kHdIndexMaxRecords || index.size()!=12+size_t(count)*80)return 4;
    std::vector<QqtHDPixels::Key> jobs;
    for(DWORD i=0;i<count;++i) {
        const auto* row=index.data()+12+size_t(i)*80;
        QqtHDPixels::Key key{};
        std::memcpy(&key.width,row+40,4);std::memcpy(&key.height,row+44,4);
        std::memcpy(key.digest.data(),row+48,32);jobs.push_back(key);
    }
    QqtHDPixels::Cache cache;
    LARGE_INTEGER frequency{};QueryPerformanceFrequency(&frequency);
    const uint64_t began=Now();
    if(!cache.Start(root,jobs,QqtHD::LoadPixelPlane))return 5;
    while(cache.Inspect().working) {
        if(Now()-began>uint64_t(frequency.QuadPart)*60) {fputs("Background preparation timed out\n",stderr);return 6;}
        Sleep(1);
    }
    const double preparedMs=1000.0*double(Now()-began)/frequency.QuadPart;
    const auto status=cache.Inspect();
    if(status.rejected || !status.prepared)return 7;
    std::vector<QqtHDPixels::Key> samples;
    // Cover the larger retained planes, rather than timing tiny glyphs only.
    std::sort(jobs.begin(),jobs.end(),[](const auto& a,const auto& b){return a.Length()>b.Length();});
    for(const auto& key:jobs)if(cache.Get(key)) {
        samples.push_back(key);if(samples.size()==128)break;
    }
    if(samples.size()<8)return 8;
    for(const auto& key:samples) {
        auto actual=cache.Get(key);
        std::vector<unsigned char> fresh;
        if(!actual || !QqtHD::LoadPixelPlane(root,key,fresh) || *actual!=fresh)return 9;
    }
    double directUs=0,cachedUs=0;uint64_t checksum=0;
    constexpr unsigned trials=5;
    for(unsigned trial=0;trial<trials;++trial) {
        // Alternate order to avoid giving only one path the earlier warm run.
        for(unsigned pass=0;pass<2;++pass) {
            const bool cached=(trial+pass)%2!=0;
            const auto start=Now();
            for(unsigned repeat=0;repeat<4;++repeat)for(const auto& key:samples) {
                if(cached) {
                    auto bytes=cache.Get(key);if(!bytes)return 10;
                    checksum+=(*bytes)[16]+bytes->back();
                } else {
                    std::vector<unsigned char> bytes;
                    if(!QqtHD::LoadPixelPlane(root,key,bytes))return 11;
                    checksum+=bytes[16]+bytes.back();
                }
            }
            const double micros=1000000.0*double(Now()-start)/frequency.QuadPart;
            if(cached)cachedUs+=micros;else directUs+=micros;
        }
    }
    const double calls=double(trials)*4*samples.size();
    printf("{\"passed\":true,\"index_records\":%lu,\"prepared_planes\":%llu,"
           "\"retained_bytes\":%zu,\"retained_entries\":%zu,\"prepare_wall_ms\":%.3f,"
           "\"sample_planes\":%zu,\"calls_each_path\":%.0f,\"direct_prepare_us\":%.3f,"
           "\"cached_acquire_us\":%.3f,\"checksum\":%llu,\"scope\":\"HD CPU/file preparation only; not game FPS\"}\n",
           count,static_cast<unsigned long long>(status.prepared),status.residentBytes,status.residentEntries,
           preparedMs,samples.size(),calls,directUs/calls,cachedUs/calls,static_cast<unsigned long long>(checksum));
    return 0;
}
