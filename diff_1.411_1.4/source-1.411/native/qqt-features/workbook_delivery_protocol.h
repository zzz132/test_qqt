#pragma once
#include <array>
#include <cstdint>
#include <cstring>
#include <map>
#include <vector>

// QDL1 is an opaque gameplay body inside the original 0x03FB / 0x041B
// envelopes. No transport key, authentication check or peer sequence changes.
namespace qqt_delivery {
constexpr uint32_t Schema = 0x7f10, MaxRecords = 65536;
constexpr uint32_t DesertSupply = 0x40000000U, DesertTransforms = 0x43c8U;
constexpr unsigned Size = 48;
enum Kind : unsigned char { Register=1, Target, Accepted, Prepared, Committed,
    Resume, Ack, Epoch, Closed, Synchronized, Retire, Retired, Supply };
enum Outcome : unsigned char { Unresolved=0, Created=1, Returned=2, Consumed=3 };
using Bytes = std::array<unsigned char, Size>;
struct Key {
    uint16_t author = 0; uint32_t sequence = 0;
    bool operator<(const Key& b) const { return author != b.author ? author < b.author : sequence < b.sequence; }
    bool operator==(const Key& b) const { return author == b.author && sequence == b.sequence; }
};
struct Frame {
    unsigned char kind=0, outcome=0;
    uint32_t game=0, epoch=0;
    uint16_t author=0, count=0;
    uint32_t sequence=0;
    uint16_t slot=0, ordinal=0;
    uint32_t scene=0, due=0;
    unsigned char row=0, col=0;
    uint32_t cursor=0, time=0;
    Key key() const { return {author,sequence}; }
    bool journal() const { return kind==Supply || kind==Target || kind==Accepted || kind==Committed || kind==Epoch || kind==Closed || kind==Retired; }
    bool sameTarget(const Frame& b) const {
        return game==b.game && key()==b.key() && count==b.count && slot==b.slot &&
            ordinal==b.ordinal && scene==b.scene && due==b.due && row==b.row && col==b.col;
    }
    bool valid() const {
        if (!game || kind<Register || kind>Supply || outcome>Consumed || cursor>MaxRecords) return false;
        if ((journal() || kind==Synchronized) && !cursor) return false;
        if ((kind==Register || kind==Prepared || kind==Retire) && cursor) return false;
        if(kind==Supply) {
            if(scene&DesertSupply) {
                const bool boss=scene==DesertSupply && !count;
                const bool pvp=scene==(DesertSupply|DesertTransforms) && count>=1 && count<=3;
                if(due!=30000 || !(boss || pvp))return false;
            }
            if(scene&0x80000000U) {
                const bool fixed=scene==0x80000000U && !count;
                const bool legacy=scene==0x800023c9U && count>=2 && count<=3;
                if(due!=30000 || !(fixed || legacy))return false;
            }
            return epoch==1 && !author && ((due==0 && (count==2 || count==3)) || (due==30000 && count<=259)) && !sequence && !slot && !ordinal && scene && !(scene&~0xc00063c9U) && !row && !col && !outcome && !time;
        }
        if (kind==Register || kind==Target || kind==Prepared || kind==Committed || kind==Retire || kind==Retired) {
            if ((kind==Retire || kind==Retired) && outcome!=Created && outcome!=Consumed) return false;
            if(kind!=Retire && kind!=Retired && outcome>Returned)return false;
            return epoch && author && sequence && count && count<=64 && slot<count && ordinal<=128 &&
                scene && scene<=149 && row<13 && col<15 && (ordinal || !due) &&
                ((kind==Prepared || kind==Committed || kind==Retire || kind==Retired) == (outcome!=Unresolved));
        }
        if (slot || ordinal || scene || due || row || col || outcome || time) return false;
        if (kind==Accepted) return epoch && author && sequence && count && count<=64;
        if (kind==Epoch) return epoch && author && !sequence && !count;
        return !author && !sequence && !count && (kind==Resume || epoch);
    }
};
inline void put(unsigned char* b, uint32_t n, unsigned count) {
    while (count) { b[--count]=static_cast<unsigned char>(n); n>>=8; }
}
inline uint32_t get(const unsigned char* b, unsigned count) {
    uint32_t n=0; while (count--) n=(n<<8)|*b++; return n;
}
inline Bytes encode(const Frame& f) {
    Bytes b{}; std::memcpy(b.data(),"QDL1",4); b[4]=1; b[5]=f.kind; b[6]=f.outcome;
    put(b.data()+8,f.game,4); put(b.data()+12,f.epoch,4); put(b.data()+16,f.author,2);
    put(b.data()+18,f.count,2); put(b.data()+20,f.sequence,4); put(b.data()+24,f.slot,2);
    put(b.data()+26,f.ordinal,2); put(b.data()+28,f.scene,4); put(b.data()+32,f.due,4);
    b[36]=f.row; b[37]=f.col; put(b.data()+40,f.cursor,4); put(b.data()+44,f.time,4); return b;
}
inline bool decode(const void* data, unsigned length, Frame& f) {
    if (!data || length!=Size) return false;
    const auto* b=static_cast<const unsigned char*>(data);
    if (std::memcmp(b,"QDL1",4) || b[4]!=1 || b[7] || b[38] || b[39]) return false;
    f={}; f.kind=b[5]; f.outcome=b[6]; f.game=get(b+8,4); f.epoch=get(b+12,4);
    f.author=uint16_t(get(b+16,2)); f.count=uint16_t(get(b+18,2)); f.sequence=get(b+20,4);
    f.slot=uint16_t(get(b+24,2)); f.ordinal=uint16_t(get(b+26,2)); f.scene=get(b+28,4);
    f.due=get(b+32,4); f.row=b[36]; f.col=b[37]; f.cursor=get(b+40,4); f.time=get(b+44,4);
    return f.valid();
}
// Admission and physical state stay in the caller. This sequencer retains the
// entire round, including ACKed positions. Never evict an identity and let an
// old packet become a new delivery. At most 256 out-of-order positions are held.
struct Journal {
    uint32_t game=0;
    std::vector<Bytes> history;
    std::map<uint32_t,Frame> gaps;
    uint32_t cursor() const { return uint32_t(history.size()); }
    bool enqueue(const Frame& f) {
        if (!f.valid() || !f.journal() || f.game!=game || !f.cursor || f.cursor>MaxRecords) return false;
        if (f.cursor<=cursor()) return history[f.cursor-1]==encode(f);
        if (f.cursor-cursor()>256) return false;
        const auto old=gaps.find(f.cursor);
        if (old!=gaps.end()) return encode(old->second)==encode(f);
        gaps.emplace(f.cursor,f); return true;
    }
    bool next(Frame& f) const {
        const auto it=gaps.find(cursor()+1); if (it==gaps.end()) return false; f=it->second; return true;
    }
    void commit(const Frame& f) { history.push_back(encode(f)); gaps.erase(f.cursor); }
};
} // namespace qqt_delivery
