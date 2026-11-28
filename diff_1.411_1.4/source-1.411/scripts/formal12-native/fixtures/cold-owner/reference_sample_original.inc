inline Snapshot OriginalSample(Provider provider,Reader reader,void* argument) {
    Snapshot out;if(!provider)return out;
    const Input before=provider(argument);out.before=before.context;if(!Live(out.before))return out;
    bool known=true;
    for(size_t i=0;i<2;++i){const auto& m=before.measurement.modules[i];if(!m.verified||!m.base||uint64_t(m.base)+imageSizes[i]>(uint64_t(1)<<32))known=false;}
    if(before.measurement.modules[0].base!=0x00400000)known=false;
    const bool qualified=before.qualification.ValidFor(before.measurement);
    if(!known)out.status=Status::ModuleUnknown;
    else if(!qualified)out.status=Status::ProfileUnverified;
    else {
        out.qualificationSHA256=before.qualification.Digest();out.status=Status::WindowUnreadable;
        std::array<uint8_t,sampleBytes> first{},second{};uint32_t firstRead=0,secondRead=0;
        for(unsigned pass=0;pass<2;++pass)for(size_t i=0;i<windows.size();++i){
            const auto& w=windows[i];const auto base=before.measurement.modules[w.module-1].base;size_t count=0;auto& bytes=pass?second:first;
            if(reader&&uint64_t(w.rva)+w.width<=imageSizes[w.module-1]&&reader(base+w.rva,bytes.data()+w.offset,w.width,count,argument)&&count==w.width)
                (pass?secondRead:firstRead)|=uint32_t(1u<<i);
        }
        out.readable=firstRead&secondRead;
        for(size_t i=0;i<windows.size();++i){const auto& w=windows[i];if((out.readable&(1u<<i))&&std::memcmp(first.data()+w.offset,second.data()+w.offset,w.width)==0){out.mask|=uint32_t(1u<<i);std::memcpy(out.values.data()+w.offset,first.data()+w.offset,w.width);}}
        if(out.mask==fullMask)out.status=Status::Ok;
    }
    const Input after=provider(argument);out.after=after.context;
    if(!(before.context==after.context)||!Live(after.context)||before.measurement.modules!=after.measurement.modules||
        before.measurement.patchGeneration!=after.measurement.patchGeneration||before.measurement.patchRegistryStable!=after.measurement.patchRegistryStable||
        before.measurement.components!=after.measurement.components||before.measurement.patchCatalogSHA256!=after.measurement.patchCatalogSHA256||
        before.measurement.componentInventoryComplete!=after.measurement.componentInventoryComplete||qualified!=after.qualification.ValidFor(after.measurement)||
        // The second provider may issue a fresh token. It cannot renew the
        // first token across expiry, clock rollback or a revoked module lease.
        (qualified&&!before.qualification.ValidFor(after.measurement))||
        before.measurement.moduleLifetimesProved!=after.measurement.moduleLifetimesProved||
        before.qualification.Digest()!=after.qualification.Digest()){
        out.values={};out.readable=out.mask=0;out.qualificationSHA256=zeroDigest;return out;
    }
    out.sealed=true;return out;
}