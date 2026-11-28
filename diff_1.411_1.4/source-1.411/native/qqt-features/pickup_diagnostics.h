#pragma once
#include <windows.h>
#include <array>
#include <atomic>
#include <cstdint>
#include <cstdio>
#include <string>

// Optional, local aggregate counters. No player identifiers, coordinates,
// chat, or packet payloads are written. File writes are bounded to once/sec
// and 64 KiB, underneath the actual game executable's directory.
namespace QqtPickupDiagnostics {
enum Stage : unsigned {
    Candidate, CandidateState, CandidateActor, CandidateInstance,
    LandingAccepted, LandingRejected, PickupAccepted, PickupRejected,
    Confirm, ConfirmState, ConfirmAuthority, ConfirmPlayer, ConfirmInstance,
    ConfirmAccepted, ConfirmRejected, RecordedFAC, RecordedFAD, Count
};
struct Counters {
    std::array<std::atomic<uint64_t>,Count> values;
    DWORD began=0,last=0;
    bool begun=false;
    Counters() {for(auto& value:values)value.store(0,std::memory_order_relaxed);}
    void add(Stage stage) { values[stage].fetch_add(1,std::memory_order_relaxed); }
    bool due(DWORD now) const { return !begun || DWORD(now-last)>=1000; }
    void flushed(DWORD now) { if(!begun){began=now;begun=true;}last=now; }
};
inline Counters counters;
inline bool enabled() {
    static const bool value=[] {
        wchar_t path[MAX_PATH]{};
        const DWORD length=GetModuleFileNameW(nullptr,path,MAX_PATH);
        if(!length||length>=MAX_PATH)return false;
        wchar_t* slash=wcsrchr(path,L'\\');if(!slash)return false;*slash=0;
        const std::wstring ini=std::wstring(path)+L"\\config\\GameCFG.ini";
        return GetPrivateProfileIntW(L"Diagnostics",L"activityPickupTrace",0,ini.c_str())==1;
    }();
    return value;
}
inline void flush(DWORD now) {
    if(!enabled()||!counters.due(now))return;
    counters.flushed(now);
    wchar_t path[MAX_PATH]{};
    const DWORD length=GetModuleFileNameW(nullptr,path,MAX_PATH);
    if(!length||length>=MAX_PATH)return;
    wchar_t* slash=wcsrchr(path,L'\\');if(!slash)return;*slash=0;
    const std::wstring log=std::wstring(path)+L"\\qqt-pickup-diagnostics.log";
    FILE* output=_wfopen(log.c_str(),L"ab");if(!output)return;
    if(std::fseek(output,0,SEEK_END)){std::fclose(output);return;}
    const long end=std::ftell(output);
    char line[768]{};
    int used=std::snprintf(line,sizeof(line),"ms=%lu",static_cast<unsigned long>(now-counters.began));
    for(unsigned i=0;i<Count&&used>0&&size_t(used)<sizeof(line);++i)
        used+=std::snprintf(line+used,sizeof(line)-size_t(used)," c%u=%llu",i,
            static_cast<unsigned long long>(counters.values[i].load(std::memory_order_relaxed)));
    if(used>0&&size_t(used)+1<sizeof(line)&&end>=0&&uint64_t(end)+unsigned(used)+1<=65536) {
        line[used++]='\n';std::fwrite(line,1,size_t(used),output);
    }
    std::fclose(output);
}
inline void add(Stage stage) {
    if(!enabled())return;
    counters.add(stage);
}
} // namespace QqtPickupDiagnostics
