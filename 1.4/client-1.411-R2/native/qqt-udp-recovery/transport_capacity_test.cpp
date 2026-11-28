// Ordinary independent-class regression with bounded socket history and
// own UDP only. No Hooks, NativeStage, protected provider, oracle, full handler,
// process access, game DLL or real server. Never equate a synthetic group with
// one actual game. Same assertions must fail before the candidate repair and
// pass after it; no production repair is implemented in this file.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "transport_observation.h"
#include <cstdio>
#include <memory>
#include <stdexcept>
#include <string>
#include <vector>
namespace R = QqtUDPRecovery;
namespace C = QqtRelayCompression;
using Bytes = C::Bytes;
static void Require(bool ok, const char* why) { if (!ok) throw std::runtime_error(why); }
static Bytes NativeVector() {
    // Fixed codec-valid synthetic native vector; no external file is required.
    // 360 bytes; SHA256 b01871b0650db29466a605712f05a0a2f5da7cc8714d34c5769eb8710985bb34.
    // This is synthetic input, never a saved player's packet.
    constexpr char hex[] =
        "0168a3fffffff10001000f424100020854060002000f424221b6d78757c405657d64bae1a7428891740d95dc734f0808de8a900efe80441434318b55c8e0357920f4a79008658d0a2ec70106537dea50f19a39fa3a004496d6652a7228e8a5f3b08a6bbc22dfd359dff2ca8e949ef7ee495aa2c7fb55593a2535f373bf6ce3d270adda81cfb6f186c67e482fb7edb9420f317c7834b280d0de7fd181bc1253f4051efc990b5b1b1d8e4f7b6b81e283eaa920a28a36a3e55bbec0b94a2d95697217777bb9e053d4133c68d52dfcb712075dc636fc003bb7449e911657230e471f156f44f4a24e65054feacd580b22683043f3f3b11ad8eed2945b5d1ebd7c5e16d2725c02fa1ad2ae6d4401d6cda22df4def6b62d7815cb01b8f581b152b075de87b08422ee64e6198b1e7b47f9f141c2151891d1a5be030e63c25a9a6f1d45bf9f0f29d875e6130e30b6867844e227ebfa412333563ea552cd40b53f437fbbfc84aba898ffca8cf8";
    auto nibble = [](char c) -> unsigned char {
        if (c >= '0' && c <= '9') return static_cast<unsigned char>(c - '0');
        if (c >= 'a' && c <= 'f') return static_cast<unsigned char>(c - 'a' + 10);
        throw std::runtime_error("invalid embedded synthetic hex");
    };
    Bytes raw;
    for (size_t i = 0; i + 1 < sizeof(hex) - 1; i += 2)
        raw.push_back(static_cast<unsigned char>((nibble(hex[i]) << 4) | nibble(hex[i + 1])));
    Require(raw.size() == 360 && C::Read(raw.data(), 2) == raw.size(), "exact synthetic native vector length");
    Require(QqtRelayCodec::Detail::Checksum(raw) == 0, "synthetic native vector checksum");
    return raw;
}
struct OwnedSocket {
    SOCKET value = INVALID_SOCKET;
    ~OwnedSocket() { if (value != INVALID_SOCKET) ::closesocket(value); }
    OwnedSocket() = default;
    OwnedSocket(const OwnedSocket&) = delete;
    OwnedSocket& operator=(const OwnedSocket&) = delete;
};
static sockaddr_in BindOwn(OwnedSocket& owner) {
    owner.value = ::socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
    Require(owner.value != INVALID_SOCKET, "own UDP socket");
    sockaddr_in address{};
    address.sin_family = AF_INET; address.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    Require(::bind(owner.value, reinterpret_cast<const sockaddr*>(&address), sizeof(address)) == 0, "own loopback bind");
    int length = sizeof(address);
    Require(::getsockname(owner.value, reinterpret_cast<sockaddr*>(&address), &length) == 0 &&
                length == static_cast<int>(sizeof(address)) && address.sin_port != 0, "own ephemeral UDP address");
    u_long nonblocking = 1;
    Require(::ioctlsocket(owner.value, FIONBIO, &nonblocking) == 0, "own nonblocking UDP");
    return address;
}
static void Ready(SOCKET socket) {
    fd_set readable{}; FD_ZERO(&readable); FD_SET(socket, &readable);
    timeval timeout{1, 500000};
    Require(::select(0, &readable, nullptr, nullptr, &timeout) == 1 && FD_ISSET(socket, &readable),
            "bounded own UDP readiness");
}
static Bytes Presence(uint32_t uin, uint16_t player) {
    Bytes data(24);
    R::Put(data.data(), data.size(), 2); R::Put(data.data() + 3, 1, 4);
    R::Put(data.data() + 7, player, 2); R::Put(data.data() + 9, uin, 4);
    R::Put(data.data() + 13, 1, 2); data[17] = 6;
    data[18] = 127; data[21] = 1; R::Put(data.data() + 22, 19000, 2);
    R::Put(data.data() + 15, QqtRelayCodec::Detail::Checksum(data), 2);
    Require(QqtRelayCodec::Detail::Checksum(data) == 0, "own synthetic presence checksum");
    return data;
}
static Bytes SealData(const C::Control& hello, const C::Key& login, const Bytes& raw) {
    Bytes encoded;
    Require(QqtRelayCodec::EncodeRelayCodec(raw.data(), raw.size(), encoded), "current ordinary codec encode");
    Require(encoded.size() == 39 && encoded.size() + C::Overhead < raw.size(), "known synthetic vector is genuinely shorter on wire");
    C::Key derived{};
    Require(C::DeriveDataKey(hello, login, derived), "derive own synthetic data key");
    Bytes out(encoded.size() + C::Overhead);
    std::memcpy(out.data(), "QRZ1", 4); R::Put(out.data() + 4, raw.size(), 2);
    for (size_t i = 6; i < 18; ++i) out[i] = static_cast<unsigned char>(i + 10);
    constexpr char domain[] = "QQTang relay codec data v1";
    Bytes aad(reinterpret_cast<const unsigned char*>(domain),
              reinterpret_cast<const unsigned char*>(domain) + sizeof(domain));
    aad.insert(aad.end(), out.begin(), out.begin() + 6);
    BCRYPT_ALG_HANDLE algorithm = nullptr;
    BCRYPT_KEY_HANDLE key = nullptr;
    bool ok = BCryptOpenAlgorithmProvider(&algorithm, BCRYPT_AES_ALGORITHM, nullptr, 0) >= 0;
    if (ok) ok = BCryptSetProperty(algorithm, BCRYPT_CHAINING_MODE,
        reinterpret_cast<PUCHAR>(const_cast<wchar_t*>(BCRYPT_CHAIN_MODE_GCM)), sizeof(BCRYPT_CHAIN_MODE_GCM), 0) >= 0;
    if (ok) ok = BCryptGenerateSymmetricKey(algorithm, &key, nullptr, 0, derived.data(),
        static_cast<ULONG>(derived.size()), 0) >= 0;
    if (ok) {
        BCRYPT_AUTHENTICATED_CIPHER_MODE_INFO auth;
        BCRYPT_INIT_AUTH_MODE_INFO(auth);
        auth.pbNonce = out.data() + 6; auth.cbNonce = 12;
        auth.pbAuthData = aad.data(); auth.cbAuthData = static_cast<ULONG>(aad.size());
        auth.pbTag = out.data() + out.size() - 16; auth.cbTag = 16;
        ULONG written = 0;
        ok = BCryptEncrypt(key, encoded.data(), static_cast<ULONG>(encoded.size()), &auth,
            nullptr, 0, out.data() + 18, static_cast<ULONG>(encoded.size()), &written, 0) >= 0 && written == encoded.size();
    }
    if (key) BCryptDestroyKey(key);
    if (algorithm) BCryptCloseAlgorithmProvider(algorithm, 0);
    SecureZeroMemory(derived.data(), derived.size());
    Require(ok, "actual CNG AES-GCM sealing");
    return out;
}

struct Peer {
    std::unique_ptr<OwnedSocket> owner;
    sockaddr_in address{};
};
struct Fixture {
    OwnedSocket relay;
    sockaddr_in server = BindOwn(relay);
    std::vector<Peer> peers;
    R::Adapter recovery;
    C::Adapter compression;
    C::Key key{};
    QqtAdventureSecurity::SessionMaterial material{};
    Bytes presence, native = NativeVector(), compressed;
    R::Packet latestProbe{};
    size_t current = 0;
    uint32_t currentStage = 0;
    ULONGLONG now = 100;
    unsigned nativeSent = 0, nativeReceived = 0, dataDelivered = 0;
    bool recoveryActive = true;
    Fixture(bool activateRecovery=true,bool activateCodec=true) {
        recoveryActive=activateRecovery;
        material.magic = 0x31415351; material.uin = static_cast<uint32_t>(C::Read(native.data()+9,4));
        material.identity[0] = 1;
        for (size_t i=0;i<key.size();++i) key[i]=material.key[i]=static_cast<unsigned char>(i+1);
        if(activateRecovery)Require(recovery.SetSession(material),"own recovery Adapter session");
        Require(compression.SetSession(material,activateCodec,now),"own independent codec session");
        presence=Presence(material.uin,static_cast<uint16_t>(C::Read(native.data()+7,2)));
    }
    SOCKET Socket(size_t index) const {
        Require(index<peers.size() && peers[index].owner->value!=INVALID_SOCKET,"own live peer");
        return peers[index].owner->value;
    }
    size_t Create() {
        Peer peer;peer.owner=std::make_unique<OwnedSocket>();peer.address=BindOwn(*peer.owner);
        peers.push_back(std::move(peer));return peers.size()-1;
    }
    void CloseObserved(size_t index) {
        SOCKET socket=Socket(index);
        Require(::closesocket(socket)==0,"actual successful close before ordinary cleanup callbacks");
        peers[index].owner->value=INVALID_SOCKET;
        recovery.ForgetSocket(socket);compression.ForgetSocket(socket);
    }
    bool ObserveBytes(size_t index,const Bytes& data,uint32_t stage) {
        const SOCKET socket=Socket(index);now+=10;
        Require(::sendto(socket,reinterpret_cast<const char*>(data.data()),static_cast<int>(data.size()),0,
                    reinterpret_cast<const sockaddr*>(&server),sizeof(server))==static_cast<int>(data.size()),
                "native original sent in full before observation");
        ++nativeSent;Ready(relay.value);
        std::array<unsigned char,C::MaxSize> actual{};sockaddr_in from{};int n=sizeof(from);
        const int count=::recvfrom(relay.value,reinterpret_cast<char*>(actual.data()),static_cast<int>(actual.size()),0,
                                  reinterpret_cast<sockaddr*>(&from),&n);
        Require(count==static_cast<int>(data.size()) &&
                    std::memcmp(actual.data(),data.data(),data.size())==0 &&
                    R::SameAddress(from,peers[index].address),"one unchanged native original and exact source reached own relay");
        ++nativeReceived;
        R::Packet probe{};
        const bool emitted=R::ObserveRecoveryAndCompression(recovery,compression,socket,data.data(),
                    static_cast<int>(data.size()),reinterpret_cast<const sockaddr*>(&server),sizeof(server),now,probe,stage);
        if(emitted){Require(R::Verify(probe,key),"authentic ordinary recovery probe");latestProbe=probe;current=index;currentStage=stage;}
        return emitted;
    }
    bool Observe(size_t index,uint32_t stage) { return ObserveBytes(index,presence,stage); }
    void Arm(size_t index,uint32_t stage) {
        // Refresh the already selected G with the same explicit synthetic stage
        // used by the upcoming candidate. Capacity never changes in this step.
        const bool emitted=Observe(index,stage);(void)emitted;
        if(recoveryActive){
            Require(current==index,"known current socket remains selected before capacity attempt");
            auto challenge=latestProbe;challenge[4]=2;challenge[35]=0x51;challenge[50]=0x41;
            R::Packet confirm{};
            Require(R::Sign(challenge,key)&&recovery.Confirm(Socket(index),challenge,server,++now,confirm),"own recovery challenge accepted");
            confirm[4]=4;
            Require(R::Sign(confirm,key)&&recovery.Acknowledge(Socket(index),confirm,server,++now),"own recovery ACK accepted");
        }else{
            Require(!emitted,"inactive recovery cannot emit control");
            current=index; // Fixture bookkeeping only; codec HELLO below proves its own selector.
        }
        C::Actions actions;compression.Poll(Socket(index),++now,stage,actions);
        Require(actions.size()==1,"selected G compression HELLO");
        C::Control hello;
        Require(C::OpenControl(actions[0].data.data(),actions[0].data.size(),key,hello)&&hello.kind==C::Hello,
                "CNG/HMAC authenticated own HELLO");
        auto ack=hello;ack.kind=C::Ack;
        for(size_t i=0;i<ack.nonce.size();++i)ack.nonce[i]=static_cast<unsigned char>(0xa0+i);
        Bytes ackBytes,decoded;C::Actions responses;
        Require(C::SealControl(ack,key,ackBytes)&&
                compression.Receive(Socket(index),ackBytes.data(),ackBytes.size(),server,++now,stage,decoded,responses)==C::ReceiveResult::Control&&
                responses.size()==1,"ordinary compression ACK/CONFIRM");
        C::Control response;
        Require(C::OpenControl(responses[0].data.data(),responses[0].data.size(),key,response)&&response.kind==C::Confirm&&
                    response.counter==hello.counter&&response.nonce==ack.nonce,"authenticate own compression confirmation");
        compressed=SealData(hello,key,native);
        currentStage=stage;
    }
    C::ReceiveResult Deliver(size_t index,const Bytes& wire,uint32_t stage) {
        Require(::sendto(relay.value,reinterpret_cast<const char*>(wire.data()),static_cast<int>(wire.size()),0,
                    reinterpret_cast<const sockaddr*>(&peers[index].address),sizeof(sockaddr_in))==static_cast<int>(wire.size()),"own relay sends exact input");
        Ready(Socket(index));std::array<unsigned char,C::MaxSize> received{};sockaddr_in from{};int n=sizeof(from);
        const int count=::recvfrom(Socket(index),reinterpret_cast<char*>(received.data()),static_cast<int>(received.size()),0,
                                  reinterpret_cast<sockaddr*>(&from),&n);
        Require(count==static_cast<int>(wire.size())&&std::memcmp(received.data(),wire.data(),wire.size())==0&&
                    R::SameAddress(from,server),"real own inbound bytes and source exact");
        Bytes decoded;C::Actions actions;
        const auto result=compression.Receive(Socket(index),received.data(),static_cast<size_t>(count),from,++now,stage,decoded,actions);
        Require(actions.empty(),"data input does not manufacture controls");
        if(result==C::ReceiveResult::Data){Require(decoded==native,"authenticated decoded native bytes exact");++dataDelivered;}
        if(result==C::ReceiveResult::Drop)Require(decoded.empty(),"drop exposes no unauthenticated native data");
        return result;
    }
};
static const char* ResultName(C::ReceiveResult result) {
    switch(result){case C::ReceiveResult::Pass:return "Pass";case C::ReceiveResult::Data:return "Data";
        case C::ReceiveResult::Control:return "Control";case C::ReceiveResult::Drop:return "Drop";}
    return "Unknown";
}
static void Scenario(unsigned rounds,bool observedClose) {
    constexpr unsigned perGroup=6; // A fixture parameter, not measured game behavior.
    Require(rounds*perGroup>FD_SETSIZE,"this scenario needs more held identities than actual FD_SETSIZE");
    Fixture f;unsigned accepted=0,rejected=0,firstRejectedGroup=0,firstRejectedPosition=0;
    bool measured=false;size_t previous=0;
    for(unsigned group=1;group<=rounds;++group){
        for(unsigned position=1;position<=perGroup;++position){
            if(observedClose&&!f.peers.empty())f.CloseObserved(previous);
            const size_t next=f.Create();const uint32_t stage=1000+group;
            const bool expectAccepted=observedClose||accepted<FD_SETSIZE;
            size_t oldCurrent=f.current;
            if(!expectAccepted&&!measured){
                f.Arm(oldCurrent,stage);
                Require(f.Deliver(oldCurrent,f.compressed,stage)==C::ReceiveResult::Data&&
                        f.Deliver(oldCurrent,f.compressed,stage)==C::ReceiveResult::Data,
                        "precondition: current G authentically decodes repeated QRZ before full-table observation");
            }
            const bool actual=f.Observe(next,stage);
            Require(actual==expectAccepted,"ordinary QUR history capacity follows actual retained identities");
            if(actual)++accepted;
            else{
                ++rejected;if(!firstRejectedGroup){firstRejectedGroup=group;firstRejectedPosition=position;}
            }
            if(!expectAccepted&&!measured){
                Require(f.current==oldCurrent,"QUR current socket is unchanged by capacity refusal");
                R::Packet probe{};sockaddr_in target{};f.now+=3101;
                const bool oldPoll=f.recovery.Poll(f.Socket(oldCurrent),f.now,probe,target,stage);
                Require(oldPoll&&R::Verify(probe,f.key)&&R::SameAddress(target,f.server),"full history retains authenticated current QUR polling");
                Require(!f.recovery.Poll(f.Socket(next),f.now,probe,target,stage),"capacity-refused new socket has no QUR role");
                const auto after1=f.Deliver(oldCurrent,f.compressed,stage);
                const auto after2=f.Deliver(oldCurrent,f.compressed,stage);
                const auto rawAfter=f.Deliver(oldCurrent,f.native,stage);
                C::Actions oldActions,newActions;
                f.compression.Poll(f.Socket(oldCurrent),++f.now,stage,oldActions);
                f.compression.Poll(f.Socket(next),++f.now,stage,newActions);
                std::printf("CAPACITY_OBSERVATION groups=%u per_group=%u capacity=%u first_refusal_group=%u position=%u old_qur_poll=1 new_qur_poll=0 qrz_before_data=2 qrz_after_1=%s qrz_after_2=%s raw_after=%s compression_old_actions=%zu compression_new_actions=%zu old_port=%u new_port=%u\n",
                            rounds,perGroup,static_cast<unsigned>(FD_SETSIZE),group,position,
                            ResultName(after1),ResultName(after2),ResultName(rawAfter),oldActions.size(),newActions.size(),
                            static_cast<unsigned>(ntohs(f.peers[oldCurrent].address.sin_port)),static_cast<unsigned>(ntohs(f.peers[next].address.sin_port)));
                Require(rawAfter==C::ReceiveResult::Pass,"ordinary raw Type2 remains Pass");
                Require(after1==C::ReceiveResult::Data&&after2==C::ReceiveResult::Data,
                        "BUSINESS_FAIL: capacity-refused new socket retired the still-current authenticated G decoder");
                Require(newActions.empty(),"BUSINESS_FAIL: a capacity-refused new socket acquired a compression selector");
                measured=true;
            }
            previous=next;
        }
    }
    Require(f.nativeSent==f.nativeReceived,"all successful native originals are accounted for");
    if(observedClose){
        Require(rejected==0&&accepted==rounds*perGroup,"observed successful close frees history across every synthetic group");
        f.Arm(f.current,1000+rounds);
        Require(f.Deliver(f.current,f.compressed,1000+rounds)==C::ReceiveResult::Data&&
                f.Deliver(f.current,f.compressed,1000+rounds)==C::ReceiveResult::Data,"close/forget control retains current authenticated decoder");
    }else{
        Require(measured&&accepted==FD_SETSIZE&&rejected==rounds*perGroup-FD_SETSIZE,"retained-live-history condition measured at exact capacity");
        Require((firstRejectedGroup-1)*perGroup+firstRejectedPosition==FD_SETSIZE+1,"first refusal depends on held handles, not game count");
    }
    std::printf("OBS groups=%u close_callback=%u native_sent=%u native_received=%u accepted=%u refused=%u first_refusal_group=%u first_refusal_position=%u decoded_data=%u\n",
                rounds,observedClose?1u:0u,f.nativeSent,f.nativeReceived,accepted,rejected,firstRejectedGroup,firstRejectedPosition,f.dataDelivered);
}
static void InactiveQURKeepsIndependentCodec() {
    Fixture f(false,true);const size_t peer=f.Create();f.Arm(peer,2001);
    Require(f.Deliver(peer,f.compressed,2001)==C::ReceiveResult::Data&&
            f.Deliver(peer,f.compressed,2001)==C::ReceiveResult::Data,"inactive QUR must not veto independently configured codec");
}
static void ThrottledCurrentCanInitiallyConfigureCodec() {
    Fixture f(true,false);const size_t peer=f.Create();
    Require(f.Observe(peer,2002),"recovery selects current socket while codec is initially disabled");
    Require(f.compression.SetSession(f.material,true,++f.now),"enable ordinary independent codec");
    // Arm observes again within the current QUR throttle interval. Codec has
    // never had a server/socket yet, so suppressing every false Probe breaks it.
    f.Arm(peer,2002);
    Require(f.Deliver(peer,f.compressed,2002)==C::ReceiveResult::Data&&
            f.Deliver(peer,f.compressed,2002)==C::ReceiveResult::Data,"current throttled observation must configure and preserve codec");
}
static void Type3CanStillLearnRelay() {
    Fixture f;const size_t room=f.Create(),gameplay=f.Create();
    Bytes type3(30);R::Put(type3.data(),type3.size(),2);R::Put(type3.data()+7,1,2);
    R::Put(type3.data()+9,f.material.uin,4);R::Put(type3.data()+13,3,2);type3[17]=12;
    R::Put(type3.data()+18,2,2);R::Put(type3.data()+20,f.material.uin+1,4);
    type3[24]=127;type3[27]=1;R::Put(type3.data()+28,19000,2);
    R::Put(type3.data()+15,QqtRelayCodec::Detail::Checksum(type3),2);
    Require(!f.ObserveBytes(room,type3,2003),"Type3 learns relay without acquiring QUR gameplay role");
    Require(f.ObserveBytes(gameplay,f.native,2003),"Type2 can select gameplay after legitimate Type3 relay learning");
    f.Arm(gameplay,2003);
    Require(f.Deliver(gameplay,f.compressed,2003)==C::ReceiveResult::Data,"Type3 bootstrap preserves subsequent codec path");
}
static void ObservedCloseFreesOneFullHistorySlot() {
    Fixture f;for(unsigned i=0;i<FD_SETSIZE;++i)Require(f.Observe(f.Create(),2004),"fill genuine held socket history");
    const size_t old=f.current;f.CloseObserved(0);const size_t next=f.Create();
    Require(f.Observe(next,2004),"successful close/Forget releases full history capacity for legitimate replacement");
    Require(f.current==next&&f.current!=old,"QUR replacement is selected after capacity is freed");
    f.Arm(next,2004);
    Require(f.Deliver(next,f.compressed,2004)==C::ReceiveResult::Data&&
            f.Deliver(next,f.compressed,2004)==C::ReceiveResult::Data,"new current decoder is authenticated after observed close frees capacity");
}
int main(){
    std::printf("SCOPE independent-classes-own-UDP-only FD_SETSIZE=%u; groups-are-not-real-matches; same-assertions-before-after; actual-run-status-is-recorded-by-runner\n",static_cast<unsigned>(FD_SETSIZE));
    WSADATA wsa{};if(::WSAStartup(MAKEWORD(2,2),&wsa)!=0)return 2;
    unsigned passed=0,failed=0;
    for(unsigned groups:{12u,16u,32u})for(bool close:{false,true}){
        try{Scenario(groups,close);++passed;std::printf("PASS capacity-keeps-current-decoder groups=%u close_callback=%u\n",groups,close?1u:0u);}
        catch(const std::exception& e){++failed;std::printf("FAIL groups=%u close_callback=%u %s WSA=%d\n",groups,close?1u:0u,e.what(),WSAGetLastError());}
    }
    const auto control=[&](const char* name,void(*test)()){
        try{test();++passed;std::printf("PASS %s\n",name);}
        catch(const std::exception& e){++failed;std::printf("FAIL %s %s WSA=%d\n",name,e.what(),WSAGetLastError());}
    };
    control("inactive-QUR-independent-codec",&InactiveQURKeepsIndependentCodec);
    control("current-QUR-throttle-initial-codec",&ThrottledCurrentCanInitiallyConfigureCodec);
    control("Type3-relay-then-gameplay",&Type3CanStillLearnRelay);
    control("observed-close-frees-full-history",&ObservedCloseFreesOneFullHistorySlot);
    if(::WSACleanup()!=0)++failed;
    std::printf("SUMMARY passed=%u failed=%u skipped=0; conditional-regression-not-incident-cause; no-real-game-match-claim\n",passed,failed);
    return failed?1:0;
}
