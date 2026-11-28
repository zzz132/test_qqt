#include "hd_pixel_cache.h"
#include <cstdio>
#include <cstring>

static DWORD owner=GetCurrentThreadId();
static std::atomic<unsigned> reads{0},wrongThread{0};
static HANDLE entered=nullptr,releaseOld=nullptr;
static QqtHDPixels::Key MakeKey(unsigned id,uint32_t width=4,uint32_t height=4) {
    QqtHDPixels::Key key{};key.digest[0]=static_cast<unsigned char>(id);
    key.width=width;key.height=height;return key;
}
static bool Load(const std::wstring& root,const QqtHDPixels::Key& key,QqtHDPixels::Bytes& out) {
    ++reads;if(GetCurrentThreadId()==owner)++wrongThread;
    if(root==L"blocked") {SetEvent(entered);if(WaitForSingleObject(releaseOld,5000)!=WAIT_OBJECT_0)return false;}
    if(root==L"corrupt")return false;
    out.assign(size_t(key.Length()),root==L"new"?0x72:0x31);return true;
}
static bool Finished(QqtHDPixels::Cache& cache) {
    for(unsigned i=0;i<5000;++i) {if(!cache.Inspect().working)return true;Sleep(1);}return false;
}
static int checks=0;
#define REQUIRE(x) do {++checks;if(!(x)) {printf("FAIL line %u: %s\n",__LINE__,#x);return 1;}}while(0)

int main() {
    using namespace QqtHDPixels;
    Cache cache;
    REQUIRE(cache.Start(L"normal",{MakeKey(1),MakeKey(1),MakeKey(2)},Load));
    REQUIRE(Finished(cache));
    REQUIRE(reads==2 && wrongThread==0);
    auto plane=cache.Get(MakeKey(1));
    REQUIRE(plane && plane->size()==80 && (*plane)[0]==0x31);
    REQUIRE(cache.Get(MakeKey(2)) && !cache.Get(MakeKey(3)));
    REQUIRE(reads==2); // cache hits perform no I/O/hash work on the caller
    REQUIRE(cache.Inspect().hits==2 && cache.Inspect().misses==1);
    REQUIRE(!cache.Get(MakeKey(1,8,2))); // a digest alone cannot substitute dimensions
    cache.Stop();
    REQUIRE(!cache.Get(MakeKey(1)) && (*plane)[0]==0x31); // upload lease survives clear

    REQUIRE(cache.Start(L"corrupt",{MakeKey(4)},Load));
    REQUIRE(Finished(cache));
    REQUIRE(!cache.Get(MakeKey(4)) && cache.Inspect().rejected==1);

    entered=CreateEventW(nullptr,TRUE,FALSE,nullptr);
    releaseOld=CreateEventW(nullptr,TRUE,FALSE,nullptr);
    REQUIRE(entered && releaseOld);
    REQUIRE(cache.Start(L"blocked",{MakeKey(5)},Load));
    REQUIRE(WaitForSingleObject(entered,5000)==WAIT_OBJECT_0);
    cache.Stop(); // never waits for blocked filesystem work
    REQUIRE(cache.Start(L"new",{MakeKey(5)},Load));
    REQUIRE(Finished(cache));
    REQUIRE(cache.Get(MakeKey(5)) && (*cache.Get(MakeKey(5)))[0]==0x72);
    SetEvent(releaseOld);
    // Starting again cannot reuse an earlier worker's mutable buffer.
    REQUIRE(cache.Get(MakeKey(5)) && (*cache.Get(MakeKey(5)))[0]==0x72);

    // Actual-size eviction: the retained cache stays within32MiB and an
    // evicted caller lease still contains its original immutable bytes.
    cache.Stop();
    REQUIRE(cache.Start(L"normal",{MakeKey(10)},Load));
    REQUIRE(Finished(cache));
    const auto large=MakeKey(20,1024,2047); // slightly below8MiB
    auto live=std::make_shared<Bytes>(size_t(large.Length()),0x56);
    cache.Remember(large,live);
    auto held=cache.Get(large);REQUIRE(held && (*held)[0]==0x56);
    for(unsigned i=21;i<26;++i) {
        auto key=MakeKey(i,1024,2047);
        cache.Remember(key,std::make_shared<Bytes>(size_t(key.Length()),static_cast<unsigned char>(i)));
    }
    REQUIRE(cache.Inspect().residentBytes<=Cache::kBudget);
    REQUIRE(cache.Inspect().residentEntries<=Cache::kEntries);
    REQUIRE(!cache.Get(large) && (*held)[0]==0x56);
    const auto before=cache.Inspect().residentBytes;
    const auto oversized=MakeKey(30,4096,4096);
    cache.Remember(oversized,std::make_shared<Bytes>(16,0));
    REQUIRE(cache.Inspect().residentBytes==before && !cache.Get(oversized));
    cache.Stop();
    // Old worker owns these handles until Load has returned. Keep them alive
    // for process teardown; the OS releases them without a callback wait.
    printf("PASS %d checks; CPU preparation used a different thread\n",checks);
    return 0;
}
