// Reuse the independent fixture's real wire builders and zlib/SHA helpers.
// Its original body is also compiled/executed unmodified by the runner.
#define wmain IndependentOriginalBoundaryMain
#include "scene_replay_receiver_bounds_test.cpp"
#undef wmain

static void Backing(const char* stage){
 auto& s=QqtSceneReplay::Get();size_t rawSize=0,rawCapacity=0,compressedSize=0,compressedCapacity=0,count=0;
 for(const auto& pair:s.assets){
  compressedSize+=pair.second.encoded->size();compressedCapacity+=pair.second.encoded->capacity();
  if(pair.second.decoded){rawSize+=pair.second.decoded->size();rawCapacity+=pair.second.decoded->capacity();++count;}
 }
 Check(rawCapacity<=QqtSceneReplay::MaxDecodedBytes,"retained decoded vector capacities within budget");
 Check(s.decodedBytes==rawCapacity,"decoded accounting equals actual retained capacity");
 Check(compressedCapacity<=16*1024*1024,"retained compressed capacities within16MiB");
 Check(s.bytes==compressedCapacity,"compressed accounting equals actual retained capacity");
 std::printf("{\"stage\":\"%s\",\"assets\":%zu,\"decoded_count\":%zu,\"decoded_size\":%zu,\"decoded_capacity\":%zu,\"decoded_charge\":%zu,\"compressed_size\":%zu,\"compressed_capacity\":%zu,\"compressed_charge\":%zu}\n",
  stage,s.assets.size(),count,rawSize,rawCapacity,s.decodedBytes,compressedSize,compressedCapacity,s.bytes);
}
static Bytes PublicAsset(const Digest& key){
 unsigned size=QqtSceneReplay::Asset(key.data(),nullptr,0);Need(size!=0,"admitted asset size query");Bytes out(size);
 Need(QqtSceneReplay::Asset(key.data(),out.data(),size)==size,"actual public cold/warm Asset");return out;
}
static void WarmColdAndLRU(){
 QqtSceneReplay::Reset();auto& s=QqtSceneReplay::Get();const auto epoch=s.epoch.load();
 std::vector<Digest> tiny,large;
 for(unsigned i=1;i<=9;++i){auto raw=Asset(1,i);tiny.push_back(Key(raw));Need(Feed('A',i,raw,epoch),"warm tiny admitted");}
 Backing("warm-nine-tiny");
 for(unsigned i=21;i<=32;++i){auto raw=Asset(1024,i);large.push_back(Key(raw));Need(Feed('A',i,raw,epoch),"large material admitted for real LRU pressure");}
 Backing("after-twelve-large-LRU-pressure");
 Need(!s.assets.at(tiny.front()).decoded,"tiny is truly cold, not simulated eviction");
 const unsigned tinySize=QqtSceneReplay::Asset(tiny.front().data(),nullptr,0);
 Check(tinySize==48&&!s.assets.at(tiny.front()).decoded,"size-only query stays cold");
 const auto original=Asset(1,1);const auto returned=PublicAsset(tiny.front());
 Check(returned==original,"cold tiny re-inflation retains exact verified bytes");
 Need(bool(s.assets.at(tiny.front()).decoded),"cold Asset admitted decoded cache");
 std::printf("{\"cold_tiny_size\":%zu,\"cold_tiny_capacity\":%zu}\n",s.assets.at(tiny.front()).decoded->size(),s.assets.at(tiny.front()).decoded->capacity());
 Backing("cold-tiny-refill");
 Check(PublicAsset(tiny.front())==original,"warm hit after cold refill exact bytes");
 for(unsigned round=0;round<2;++round)for(size_t i=0;i<large.size();++i){
  auto out=PublicAsset(large[i]);Digest key{},actual{};unsigned width=0,height=0;
  Check(QqtSceneData::Asset(out,key,width,height)&&key==large[i]&&width==1024&&height==1024,"LRU output structure and content identity");
  Check(QqtSceneReplay::Hash(out.data()+36,out.size()-36,actual)&&actual==key,"real SHA unchanged after cold decode");
  Backing("LRU-cold-warm-cycle");
 }
 Check(s.assets.size()==21&&s.decodedLRU.size()<s.assets.size(),"raw eviction preserves all compressed records");
 QqtSceneReplay::Reset();Check(s.assets.empty()&&s.decodedLRU.empty()&&!s.bytes&&!s.decodedBytes,"Reset clears actual cache charges");
}
static void PendingBacking(){
 QqtSceneReplay::Reset();auto& s=QqtSceneReplay::Get();const auto epoch=s.epoch.load();
 const auto raw=Asset(1024,777,true),encoded=QqtSceneCodec::Deflate(raw.data(),raw.size());Need(!encoded.empty(),"noise encoded");
 size_t peak=0;
 for(size_t offset=0;offset<encoded.size();offset+=58000){const size_t count=std::min(size_t(58000),encoded.size()-offset);Bytes packet(15+count);
  packet[0]='C';packet[1]='A';packet[2]=2;BE32(packet,3,1);BE32(packet,7,unsigned(encoded.size()));BE32(packet,11,unsigned(offset));
  std::memcpy(packet.data()+15,encoded.data()+offset,count);bool published=false;
  Need(QqtSceneReplay::Receive(packet.data(),packet.size(),epoch,published)&&!published,"actual58000-byte partial transfer");peak=std::max(peak,s.partial.capacity());
 }
 Check(peak<=QqtSceneData::MaxAsset,"pending retained capacity never exceeds single-blob limit");
 std::printf("{\"pending_peak_capacity\":%zu,\"declared_total\":%zu,\"MaxAsset\":%zu,\"partial_empty_after_commit\":%s}\n",peak,encoded.size(),QqtSceneData::MaxAsset,s.partial.empty()?"true":"false");
 Backing("large-pending-to-cache-commit");QqtSceneReplay::Reset();
}
int wmain(int argc,wchar_t** argv){try{
 SetPriorityClass(GetCurrentProcess(),BELOW_NORMAL_PRIORITY_CLASS);Need(argc==2,"exact paired zlib path");
 HMODULE z=LoadLibraryExW(argv[1],nullptr,LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|LOAD_LIBRARY_SEARCH_DEFAULT_DIRS);Need(z!=nullptr,"real shipped zlib");
 WarmColdAndLRU();PendingBacking();QqtSceneReplay::Reset();FreeLibrary(z);
 std::printf("{\"checks\":%u,\"failures\":%u,\"actual_vector_capacity_measurement\":true,\"real_zlib_SHA\":true,\"game_network_GPU\":false}\n",checks,failed);return failed?23:0;
}catch(const std::exception& e){std::fprintf(stderr,"fixture failure: %s\n",e.what());return 24;}}
