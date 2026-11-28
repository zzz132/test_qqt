#include "relay_compression.h"
#include <cassert>
#include <iostream>
#include <string>
using namespace QqtRelayCompression;
static Bytes Hex(const std::string& text) {
    assert(text.size()%2 == 0); Bytes out;
    for (size_t i=0; i<text.size(); i+=2) out.push_back(static_cast<unsigned char>(std::stoul(text.substr(i,2), nullptr,16)));
    return out;
}
static Bytes Input() { std::string line; assert(std::getline(std::cin,line)); return Hex(line); }
static sockaddr_in Address(unsigned short port) {
    sockaddr_in a{}; a.sin_family=AF_INET; a.sin_port=htons(port); a.sin_addr.s_addr=htonl(0x7f000001); return a;
}
static std::array<unsigned char,24> Presence(uint32_t uin, uint16_t player) {
    std::array<unsigned char,24> p{}; QqtUDPRecovery::Put(p.data(),p.size(),2);
    QqtUDPRecovery::Put(p.data()+7,player,2); QqtUDPRecovery::Put(p.data()+9,uin,4); QqtUDPRecovery::Put(p.data()+13,1,2); return p;
}
// Isolated test-only relay producer; production client only opens data.
static Bytes SealData(const Control& p,const Key& login,const Bytes& encoded,size_t original,const unsigned char* nonce=nullptr) {
    Key derived{}; assert(DeriveDataKey(p,login,derived));
    Bytes out(encoded.size()+Overhead); std::memcpy(out.data(),"QRZ1",4); QqtUDPRecovery::Put(out.data()+4,original,2);
    for(size_t i=6;i<18;++i) out[i]=nonce?nonce[i-6]:7;
    constexpr char domain[]="QQTang relay codec data v1";
    Bytes aad(reinterpret_cast<const unsigned char*>(domain),reinterpret_cast<const unsigned char*>(domain)+sizeof(domain));
    aad.insert(aad.end(),out.begin(),out.begin()+6);
    BCRYPT_ALG_HANDLE alg=nullptr; BCRYPT_KEY_HANDLE key=nullptr;
    assert(BCryptOpenAlgorithmProvider(&alg,BCRYPT_AES_ALGORITHM,nullptr,0)>=0);
    assert(BCryptSetProperty(alg,BCRYPT_CHAINING_MODE,reinterpret_cast<PUCHAR>(const_cast<wchar_t*>(BCRYPT_CHAIN_MODE_GCM)),sizeof(BCRYPT_CHAIN_MODE_GCM),0)>=0);
    assert(BCryptGenerateSymmetricKey(alg,&key,nullptr,0,derived.data(),32,0)>=0);
    BCRYPT_AUTHENTICATED_CIPHER_MODE_INFO auth; BCRYPT_INIT_AUTH_MODE_INFO(auth);
    auth.pbNonce=out.data()+6;auth.cbNonce=12;auth.pbAuthData=aad.data();auth.cbAuthData=static_cast<ULONG>(aad.size());
    auth.pbTag=out.data()+out.size()-16;auth.cbTag=16;ULONG written=0;
    assert(BCryptEncrypt(key,const_cast<PUCHAR>(encoded.data()),static_cast<ULONG>(encoded.size()),&auth,nullptr,0,out.data()+18,static_cast<ULONG>(encoded.size()),&written,0)>=0);
    assert(written==encoded.size()); BCryptDestroyKey(key); BCryptCloseAlgorithmProvider(alg,0); SecureZeroMemory(derived.data(),derived.size()); return out;
}
int main() {
    WSADATA wsa{}; assert(WSAStartup(MAKEWORD(2,2),&wsa)==0);
    const Bytes keyWire=Input(),helloWire=Input(),ackWire=Input(),goData=Input(),raw=Input(),encoded=Input();
    assert(keyWire.size()==32 && raw.size()<=MaxSize && encoded.size()+Overhead<raw.size());
    Key key{}; std::copy(keyWire.begin(),keyWire.end(),key.begin());
    Control hello,ack; assert(OpenControl(helloWire.data(),helloWire.size(),key,hello));
    assert(OpenControl(ackWire.data(),ackWire.size(),key,ack)); assert(hello.kind==Hello && ack.kind==Ack);
    Bytes actual; assert(SealControl(hello,key,actual) && actual==helloWire); assert(SealControl(ack,key,actual) && actual==ackWire);
    Key dataKey{}; assert(DeriveDataKey(hello,key,dataKey));
    assert(OpenData(goData.data(),goData.size(),dataKey,actual) && actual==raw);
    assert(SealData(hello,key,encoded,raw.size(),goData.data()+6)==goData);
    std::string confirmLine;
    if(std::getline(std::cin,confirmLine)&&!confirmLine.empty()) {
        const Bytes goConfirm=Hex(confirmLine);Control signedConfirm=ack;signedConfirm.kind=Confirm;
        assert(SealControl(signedConfirm,key,actual)&&actual==goConfirm);
        Control parsedConfirm;assert(OpenControl(goConfirm.data(),goConfirm.size(),key,parsedConfirm)&&parsedConfirm.kind==Confirm);
    } else std::cerr<<"Go Confirm vector absent; challenge/Confirm tested by local CNG state-machine fixture only\n";
    for(size_t i=0;i<helloWire.size();++i) { auto bad=helloWire;bad[i]^=1;Control p;assert(!OpenControl(bad.data(),bad.size(),key,p)); }
    for(size_t n=0;n<helloWire.size();++n) { Control p;assert(!OpenControl(helloWire.data(),n,key,p)); }
    auto tail=helloWire;tail.push_back(0);assert(!OpenControl(tail.data(),tail.size(),key,ack));
    for(size_t i=0;i<goData.size();++i) { auto bad=goData;bad[i]^=1;assert(!OpenData(bad.data(),bad.size(),dataKey,actual)&&actual.empty()); }
    for(size_t n=0;n<goData.size();++n) assert(!OpenData(goData.data(),n,dataKey,actual)&&actual.empty());
    auto badSize=goData;QqtUDPRecovery::Put(badSize.data()+4,1025,2);assert(!OpenData(badSize.data(),badSize.size(),dataKey,actual));
    auto badCodec=SealData(hello,key,Bytes{128,1},raw.size()); assert(!OpenData(badCodec.data(),badCodec.size(),dataKey,actual));
    Control changed=hello;changed.counter++;Key sameKey{};assert(DeriveDataKey(changed,key,sameKey)&&sameKey==dataKey);
    changed.game++;assert(DeriveDataKey(changed,key,sameKey)&&!OpenData(goData.data(),goData.size(),sameKey,actual));
    changed=hello;changed.player++;assert(DeriveDataKey(changed,key,sameKey)&&!OpenData(goData.data(),goData.size(),sameKey,actual));
    changed=hello;changed.nonce[0]^=1;assert(DeriveDataKey(changed,key,sameKey)&&!OpenData(goData.data(),goData.size(),sameKey,actual));
    for(int field=0;field<7;++field) {
        auto p=hello;
        if(field==0)p.kind=4;if(field==1)p.identity={};if(field==2)p.uin=0;if(field==3)p.player=0;
        if(field==4)p.game=0;if(field==5)p.counter=0;if(field==6)p.nonce={};
        assert(!SealControl(p,key,actual));
    }
    QqtAdventureSecurity::SessionMaterial material{};material.magic=0x31415351;material.uin=hello.uin;
    std::memcpy(material.key,key.data(),32);std::memcpy(material.identity,hello.identity.data(),16);
    const auto server=Address(18000),wrong=Address(18001);const auto presence=Presence(hello.uin,hello.player);
    Adapter adapter;Actions actions,responses;Bytes decoded;
    auto receive=[&](const Bytes& data,uint64_t now,uint32_t stage=77,SOCKET socket=5) {
        responses.clear();return adapter.Receive(socket,data.data(),data.size(),server,now,stage,decoded,responses);
    };
    auto observe=[&](SOCKET socket,uint32_t stage,const sockaddr_in& target,uint16_t player=0) {
        const auto packet=player?Presence(hello.uin,player):presence;
        adapter.ObserveNative(socket,packet.data(),static_cast<int>(packet.size()),reinterpret_cast<const sockaddr*>(&target),sizeof(target),stage);
    };
    auto poll=[&](SOCKET socket,uint64_t now,uint32_t stage) { actions.clear();adapter.Poll(socket,now,stage,actions); };
    auto control=[&]() { assert(actions.size()==1);Control p;assert(OpenControl(actions[0].data.data(),actions[0].data.size(),key,p));return p; };
    auto acknowledgement=[&](Control p) { p.kind=Ack; for(size_t i=0;i<p.nonce.size();++i)p.nonce[i]=static_cast<unsigned char>(0xa0+i);Bytes wire;assert(SealControl(p,key,wire));return wire; };
    assert(receive(raw,0)==ReceiveResult::Pass);assert(receive(goData,0)==ReceiveResult::Drop);
    assert(adapter.SetSession(material,false,0)&&!adapter.Enabled());observe(5,77,server);poll(5,0,77);assert(actions.empty());
    assert(adapter.SetSession(material,true,0));observe(5,0,server);poll(5,0,0);assert(actions.empty());
    observe(5,77,server);poll(5,0,77);auto first=control();assert(first.counter==1&&first.game==77);
    auto firstData=SealData(first,key,encoded,raw.size());
    assert(receive(firstData,1)==ReceiveResult::Data&&decoded==raw); // data before/lost ACK
    assert(receive(firstData,2)==ReceiveResult::Data&&decoded==raw); // valid duplicate preserved
    assert(adapter.Receive(5,firstData.data(),firstData.size(),wrong,3,77,decoded,responses)==ReceiveResult::Drop);
    assert(receive(firstData,3,77,6)==ReceiveResult::Drop);
    poll(5,2999,77);assert(actions.empty());poll(5,3000,77);auto second=control();assert(second.counter==2&&second.nonce==first.nonce);
    assert(receive(acknowledgement(first),3000)==ReceiveResult::Drop&&responses.empty()); // latest counter, not merely > last ACK
    auto future=second;future.counter++;assert(receive(acknowledgement(future),3000)==ReceiveResult::Drop&&responses.empty());
    auto wrongPlayer=second;wrongPlayer.player++;assert(receive(acknowledgement(wrongPlayer),3000)==ReceiveResult::Drop&&responses.empty());
    auto secondAck=acknowledgement(second);assert(receive(secondAck,3001)==ReceiveResult::Control);
    assert(responses.size()==1);Control confirm,challenge;
    assert(OpenControl(responses[0].data.data(),responses[0].data.size(),key,confirm)&&confirm.kind==Confirm);
    assert(OpenControl(secondAck.data(),secondAck.size(),key,challenge)&&confirm.nonce==challenge.nonce&&confirm.nonce!=second.nonce&&confirm.counter==second.counter);
    assert(!DeriveDataKey(challenge,key,sameKey)&&!DeriveDataKey(confirm,key,sameKey));
    assert(receive(acknowledgement(first),3002)==ReceiveResult::Drop); // reordered ACK cannot roll back
    assert(receive(secondAck,3003)==ReceiveResult::Drop&&responses.empty());
    assert(receive(firstData,3004)==ReceiveResult::Data&&decoded==raw); // challenge never changes data key
    poll(5,12999,77);assert(actions.empty());poll(5,13000,77);auto renewal=control();assert(renewal.counter==3&&renewal.nonce==first.nonce);
    assert(receive(firstData,13001,78)==ReceiveResult::Drop);poll(5,13002,78);auto stage=control();assert(stage.counter>renewal.counter&&stage.nonce!=first.nonce);
    assert(receive(secondAck,13003,78)==ReceiveResult::Drop&&responses.empty());assert(receive(firstData,13004,78)==ReceiveResult::Drop);
    auto stageData=SealData(stage,key,encoded,raw.size());assert(receive(stageData,13005,78)==ReceiveResult::Data);
    adapter.ForgetSocket(6);assert(receive(stageData,13006,78)==ReceiveResult::Data);
    adapter.ForgetSocket(5);assert(receive(stageData,13007,78)==ReceiveResult::Drop);poll(5,13008,78);assert(actions.empty());
    observe(5,78,server);poll(5,13009,78);auto reopen=control();assert(reopen.counter>stage.counter&&reopen.nonce!=stage.nonce);
    assert(receive(stageData,13010,78)==ReceiveResult::Drop);
    assert(receive(acknowledgement(stage),13010,78)==ReceiveResult::Drop&&responses.empty()); // same-port, same-stage rebuilt context
    observe(6,78,server);poll(6,13011,78);auto socket=control();assert(socket.nonce!=reopen.nonce);
    observe(6,78,server,hello.player+1);poll(6,13012,78);auto player=control();assert(player.nonce!=socket.nonce&&player.player==hello.player+1);
    observe(6,78,wrong);poll(6,13013,78);assert(actions.empty()); // pinned endpoint switch fails back to raw
    observe(6,78,wrong);poll(6,13014,78);assert(actions.empty());
    observe(5,77,server);poll(5,14000,77);auto current=control();auto currentData=SealData(current,key,encoded,raw.size());
    assert(adapter.SetSession(material,false,15000)&&!adapter.Enabled());
    assert(receive(acknowledgement(current),15001)==ReceiveResult::Drop&&responses.empty());poll(5,16000,77);assert(actions.empty());
    assert(receive(currentData,44999)==ReceiveResult::Data&&decoded==raw);
    assert(adapter.SetSession(material,false,44000)); // repeating disabled must not extend lease
    assert(receive(currentData,45000)==ReceiveResult::Drop);assert(receive(raw,45001)==ReceiveResult::Pass);
    assert(adapter.SetSession(material,true,46000));poll(5,46000,77);auto enabled=control();assert(enabled.nonce!=current.nonce&&enabled.counter>current.counter);
    auto enabledData=SealData(enabled,key,encoded,raw.size());assert(receive(enabledData,46001)==ReceiveResult::Data);
    assert(adapter.SetSession(material,false,47000));assert(adapter.SetSession(material,true,48000));poll(5,48000,77);auto quick=control();assert(quick.nonce==enabled.nonce&&quick.counter>enabled.counter);
    assert(receive(enabledData,48001)==ReceiveResult::Data);
    auto invalid=material;invalid.key[0]^=1;assert(!adapter.SetSession(invalid,true,48002));assert(receive(enabledData,48003)==ReceiveResult::Data);
    invalid=material;invalid.identity[0]^=1;assert(!adapter.SetSession(invalid,true,48004));
    auto replacement=material;replacement.identity[0]^=1;replacement.key[0]^=1;assert(adapter.SetSession(replacement,true,49000));
    assert(receive(enabledData,49001)==ReceiveResult::Drop);poll(5,49002,77);assert(actions.empty());
    observe(5,77,wrong);poll(5,49003,77);assert(actions.size()==1); // new login may pin new relay
    // Real ordinary UDP fixture. MSG_PEEK performs no socket consumption;
    // repeated data remains byte-identical, and own controls never reach raw.
    const SOCKET relay=::socket(AF_INET,SOCK_DGRAM,0), client=::socket(AF_INET,SOCK_DGRAM,0);
    assert(relay!=INVALID_SOCKET&&client!=INVALID_SOCKET);
    auto bindAddress=Address(0);assert(::bind(relay,reinterpret_cast<const sockaddr*>(&bindAddress),sizeof(bindAddress))==0);
    assert(::bind(client,reinterpret_cast<const sockaddr*>(&bindAddress),sizeof(bindAddress))==0);
    sockaddr_in relayAddress{},clientAddress{};int addressSize=sizeof(sockaddr_in);
    assert(getsockname(relay,reinterpret_cast<sockaddr*>(&relayAddress),&addressSize)==0);
    addressSize=sizeof(sockaddr_in);assert(getsockname(client,reinterpret_cast<sockaddr*>(&clientAddress),&addressSize)==0);
    DWORD timeout=1000;assert(setsockopt(client,SOL_SOCKET,SO_RCVTIMEO,reinterpret_cast<const char*>(&timeout),sizeof(timeout))==0);
    Adapter loop;assert(loop.SetSession(material,true,0));
    loop.ObserveNative(client,presence.data(),static_cast<int>(presence.size()),reinterpret_cast<const sockaddr*>(&relayAddress),sizeof(relayAddress),77);
    Actions loopActions;loop.Poll(client,0,77,loopActions);assert(loopActions.size()==1);
    Control loopContext;assert(OpenControl(loopActions[0].data.data(),loopActions[0].data.size(),key,loopContext));
    const auto loopAck=acknowledgement(loopContext),loopData=SealData(loopContext,key,encoded,raw.size());
    auto send=[&](const Bytes& bytes) { assert(sendto(relay,reinterpret_cast<const char*>(bytes.data()),static_cast<int>(bytes.size()),0,reinterpret_cast<const sockaddr*>(&clientAddress),sizeof(clientAddress))==static_cast<int>(bytes.size())); };
    uint64_t loopNow=10;
    auto recv=[&](int flags) {
        std::array<unsigned char,1024> bytes{};sockaddr_in from{};int fromSize=sizeof(from);
        const int n=recvfrom(client,reinterpret_cast<char*>(bytes.data()),static_cast<int>(bytes.size()),flags,reinterpret_cast<sockaddr*>(&from),&fromSize);
        assert(n>0&&QqtUDPRecovery::SameAddress(from,relayAddress));
        responses.clear();return loop.Receive(client,bytes.data(),static_cast<size_t>(n),from,loopNow,77,decoded,responses);
    };
    send(loopAck);assert(recv(MSG_PEEK)==ReceiveResult::Control);assert(recv(MSG_PEEK)==ReceiveResult::Drop);assert(recv(0)==ReceiveResult::Drop);
    send(loopData);assert(recv(MSG_PEEK)==ReceiveResult::Data&&decoded==raw);assert(recv(MSG_PEEK)==ReceiveResult::Data&&decoded==raw);assert(recv(0)==ReceiveResult::Data&&decoded==raw);
    send(raw);assert(recv(0)==ReceiveResult::Pass);
    assert(loop.SetSession(material,false,100));loopNow=101;
    send(loopData);assert(recv(0)==ReceiveResult::Data);
    auto changedPlayer=Presence(hello.uin,hello.player+1);
    loop.ObserveNative(client,changedPlayer.data(),static_cast<int>(changedPlayer.size()),reinterpret_cast<const sockaddr*>(&relayAddress),sizeof(relayAddress),77);
    send(loopData);assert(recv(0)==ReceiveResult::Drop); // disabled grace cannot survive player change
    assert(closesocket(client)==0&&closesocket(relay)==0);
    std::cout<<"PASS x86 CNG/Go three-leg control and AESGCM; latest-counter challenge/Confirm; disabled cannot confirm; bounds/tamper/malformed; data-before-ACK/duplicates; retry/renewal/reordering; socket/player/stage/login/endpoint resets; disabled 30s drain and raw pass\n";
    SecureZeroMemory(&material,sizeof(material));WSACleanup();return 0;
}
