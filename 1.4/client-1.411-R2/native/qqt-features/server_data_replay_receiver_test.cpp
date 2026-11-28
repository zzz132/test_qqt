#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "scene_replay_receiver.h"
#include "spectator_replay_status.h"
#include <cassert>
#include <cstdio>

using Bytes = QqtSceneData::Bytes;
static Bytes Read(const std::wstring& name) {
    HANDLE file=CreateFileW(name.c_str(),GENERIC_READ,FILE_SHARE_READ,nullptr,OPEN_EXISTING,FILE_ATTRIBUTE_NORMAL,nullptr);
    assert(file!=INVALID_HANDLE_VALUE);
    LARGE_INTEGER size{};assert(GetFileSizeEx(file,&size) && !size.HighPart && size.LowPart<=QqtSceneData::MaxFrame+4096);
    Bytes raw(size.LowPart);DWORD read=0;
    assert(ReadFile(file,raw.data(),DWORD(raw.size()),&read,nullptr) && read==raw.size());CloseHandle(file);return raw;
}
static Bytes Frame(unsigned* version=nullptr,bool completed=false) {
    unsigned local=0;if(!version)version=&local;
    unsigned n=QqtSceneReplay::Read(nullptr,0,version,completed);Bytes raw(n);
    if(n)assert(QqtSceneReplay::Read(raw.data(),n,version,completed)==n);return raw;
}
static void PutBE(Bytes& raw,unsigned at,uint32_t value) {
    for(int i=3;i>=0;--i){raw[at+i]=static_cast<unsigned char>(value);value>>=8;}
}
int wmain(int argc,wchar_t** argv) {
    assert(argc==3);
    HMODULE zlib=LoadLibraryExW(argv[1],nullptr,LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|LOAD_LIBRARY_SEARCH_DEFAULT_DIRS);assert(zlib);
    const std::wstring dir=std::wstring(argv[2])+L"/";
    const auto first=Read(dir+L"first-S.qsv"),last=Read(dir+L"last-S.qsv");
    const auto retry=Read(dir+L"first-retry-S.qsv"),corrupt=Read(dir+L"corrupt-last-S.qsv");
    const auto alteredRetry=Read(dir+L"altered-same-sequence-S.qsv");
    QqtSceneReplay::Reset();const auto epoch=QqtSceneReplay::Get().epoch.load();bool published=false;
    assert(QqtSceneReplay::Receive(first.data(),first.size(),epoch,published) && published);
    unsigned firstVersion=0;const auto firstRaw=Frame(&firstVersion);
    QqtSceneData::Frame parsedFirst;assert(QqtSceneData::Parse(firstRaw,parsedFirst));
    assert(parsedFirst.references.empty() && parsedFirst.commands.size()>100);
    const auto firstSeq=QqtSceneData::BE32(first.data()+3),lastSeq=QqtSceneData::BE32(last.data()+3);
    assert(firstSeq && lastSeq>firstSeq && !firstRaw.empty());
    assert(QqtSceneReplay::Receive(retry.data(),retry.size(),epoch,published) && !published);
    unsigned version=0;assert(Frame(&version)==firstRaw && version==firstVersion);
    assert(!QqtSceneReplay::Receive(corrupt.data(),corrupt.size(),epoch,published) && !published);
    assert(Frame(&version)==firstRaw && version==firstVersion);
    const auto complete=Read(dir+L"complete-T.qsv"),buffer=Read(dir+L"buffering-T.qsv"),stale=Read(dir+L"stale-T.qsv");
    QqtReplayStatus::State timeline;
    assert(timeline.Accept(buffer.data(),buffer.size(),firstSeq));
    assert(!timeline.Accept(complete.data(),complete.size(),firstSeq) && !timeline.Terminal());
    assert(timeline.Accept(stale.data(),stale.size(),firstSeq) && !timeline.Terminal());
    assert(QqtSceneReplay::Receive(last.data(),last.size(),epoch,published) && published);
    const auto lastRaw=Frame(&version);const unsigned lastVersion=version;
    QqtSceneData::Frame parsedLast;assert(QqtSceneData::Parse(lastRaw,parsedLast));
    assert(parsedLast.references.empty() && parsedLast.commands.size()>=parsedFirst.commands.size() && lastRaw!=firstRaw);
    assert(!QqtSceneReplay::Receive(alteredRetry.data(),alteredRetry.size(),epoch,published) && !published);
    assert(Frame(&version)==lastRaw && version==lastVersion);
    // Exercise actual fragmented duplicate handling, not only one-part frames.
    const unsigned total=QqtSceneData::BE32(last.data()+7);
    for(unsigned offset=0;offset<total;offset+=503) {
        unsigned count=std::min(503u,total-offset);Bytes part(last.begin(),last.begin()+15);
        part[2]=offset+count==total?1:2;PutBE(part,11,offset);
        part.insert(part.end(),last.begin()+15+offset,last.begin()+15+offset+count);
        assert(QqtSceneReplay::Receive(part.data(),part.size(),epoch,published) && !published);
    }
    assert(Frame(&version)==lastRaw && version==lastVersion);
    assert(timeline.Accept(complete.data(),complete.size(),lastSeq) && timeline.status==2 && timeline.Terminal());
    QqtReplayStatus::State bad;const auto future=Read(dir+L"future-ack-T.qsv");
    assert(bad.Accept(future.data(),future.size(),firstSeq) && bad.status==4);
    assert(!QqtSceneReplay::Receive(first.data(),first.size(),epoch,published));
    auto& state=QqtSceneReplay::Get();AcquireSRWLockExclusive(&state.lock);state.at=GetTickCount64()-3001;ReleaseSRWLockExclusive(&state.lock);
    assert(Frame().empty() && Frame(nullptr,true)==lastRaw);
    QqtSceneReplay::Reset();assert(Frame(nullptr,true).empty());
    assert(!QqtSceneReplay::Receive(first.data(),first.size(),epoch,published));
    const auto newEpoch=state.epoch.load();
    assert(QqtSceneReplay::Receive(first.data(),first.size(),newEpoch,published) && published);
    std::printf("PASS actual server QSC2: first/last commands=%zu/%zu; transfer sequences=%u/%u; no material inventions; duplicate/fragmented retry idempotent; altered valid-zlib retry and corrupt frame refused; terminal waits decoded ACK; stale epoch refused; final-frame hold/reset verified\n",parsedFirst.commands.size(),parsedLast.commands.size(),firstSeq,lastSeq);
    QqtSceneReplay::Reset();FreeLibrary(zlib);
}
