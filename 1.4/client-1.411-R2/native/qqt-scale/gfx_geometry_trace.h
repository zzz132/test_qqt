#pragma once
// Test-only observation of the original GFX submission, not a draw modifier.
#if defined(QQT_SCALE_TEST) && defined(QQT_SCALE_GEOMETRY_TRACE)
static bool gfxGeometryTraceEnabled=false;
static unsigned gfxGeometryTraceSequence=0;
static unsigned gfxGeometryTraceFrame=0;
static void TraceGfxPrimitive(IDirect3DDevice8* device,D3DPRIMITIVETYPE type,UINT start,UINT count,const void* immediate=nullptr,UINT immediateStride=0,UINT vertexOverride=0) {
    if(!gfxGeometryTraceEnabled || gfxGeometryTraceSequence>=10000)return;
    FILE* file=fopen("gfx-geometry-trace.jsonl","a");if(!file)return;
    DWORD fvf=0;D3DVIEWPORT8 viewport{};IDirect3DVertexBuffer8* buffer=nullptr;UINT stride=0;
    device->GetVertexShader(&fvf);device->GetViewport(&viewport);
    HRESULT hr=immediate?S_OK:device->GetStreamSource(0,&buffer,&stride);
    if(immediate)stride=immediateStride;
    UINT vertices=type==D3DPT_TRIANGLEFAN || type==D3DPT_TRIANGLESTRIP?count+2:
        type==D3DPT_TRIANGLELIST?count*3:type==D3DPT_LINELIST?count*2:type==D3DPT_LINESTRIP?count+1:count;
    if(vertexOverride)vertices=vertexOverride;
    fprintf(file,"{\"frame\":%u,\"sequence\":%u,\"type\":%u,\"start\":%u,\"primitives\":%u,\"fvf\":%lu,\"stride\":%u,\"viewport\":[%lu,%lu,%lu,%lu,%.9g,%.9g]",
        gfxGeometryTraceFrame,gfxGeometryTraceSequence++,unsigned(type),start,count,static_cast<unsigned long>(fvf),stride,
        static_cast<unsigned long>(viewport.X),static_cast<unsigned long>(viewport.Y),
        static_cast<unsigned long>(viewport.Width),static_cast<unsigned long>(viewport.Height),double(viewport.MinZ),double(viewport.MaxZ));
    DWORD minFilter=0,magFilter=0,alphaTest=0,alphaRef=0,alphaFunc=0,blend=0;
    device->GetTextureStageState(0,D3DTSS_MINFILTER,&minFilter);
    device->GetTextureStageState(0,D3DTSS_MAGFILTER,&magFilter);
    device->GetRenderState(D3DRS_ALPHATESTENABLE,&alphaTest);
    device->GetRenderState(D3DRS_ALPHAREF,&alphaRef);
    device->GetRenderState(D3DRS_ALPHAFUNC,&alphaFunc);
    device->GetRenderState(D3DRS_ALPHABLENDENABLE,&blend);
    fprintf(file,",\"filters\":[%lu,%lu],\"alpha\":[%lu,%lu,%lu,%lu]",minFilter,magFilter,alphaTest,alphaRef,alphaFunc,blend);
    IDirect3DBaseTexture8* texture=nullptr;
    if(SUCCEEDED(device->GetTexture(0,&texture)) && texture && texture->GetType()==D3DRTYPE_TEXTURE) {
        D3DSURFACE_DESC desc{};
        if(SUCCEEDED(static_cast<IDirect3DTexture8*>(texture)->GetLevelDesc(0,&desc)))
            fprintf(file,",\"texture\":[%lu,%lu]",static_cast<unsigned long>(desc.Width),static_cast<unsigned long>(desc.Height));
    }
    if(texture)texture->Release();
    const D3DTRANSFORMSTATETYPE stages[3]={D3DTS_WORLD,D3DTS_VIEW,D3DTS_PROJECTION};
    const char* names[3]={"world","view","projection"};
    for(int i=0;i<3;++i) {
        D3DMATRIX matrix{};
        if(SUCCEEDED(device->GetTransform(stages[i],&matrix))) {
            fprintf(file,",\"%s\":[",names[i]);
            const float* cells=reinterpret_cast<const float*>(&matrix);
            for(int j=0;j<16;++j)fprintf(file,"%s%.9g",j?",":"",double(cells[j]));
            fprintf(file,"]");
        }
    }
    D3DVERTEXBUFFER_DESC desc{};BYTE* data=nullptr;
    if(immediate && stride && stride<=256 && vertices<=512) {
        const auto* bytes=static_cast<const unsigned char*>(immediate);
        fprintf(file,",\"vertices_hex\":[");
        for(UINT i=0;i<vertices;++i) {
            fprintf(file,"%s\"",i?",":"");
            for(UINT j=0;j<stride;++j)fprintf(file,"%02x",unsigned(bytes[size_t(i)*stride+j]));
            fprintf(file,"\"");
        }
        fprintf(file,"]");
    }
    if(SUCCEEDED(hr) && buffer && stride && stride<=256 && vertices<=512 &&
       SUCCEEDED(buffer->GetDesc(&desc)) && (uint64_t(start)+vertices)*stride<=desc.Size) {
        hr=buffer->Lock(start*stride,vertices*stride,&data,(desc.Usage&D3DUSAGE_WRITEONLY)?0:D3DLOCK_READONLY);
        if(SUCCEEDED(hr) && data) {
            fprintf(file,",\"vertices_hex\":[");
            for(UINT i=0;i<vertices;++i) {
                fprintf(file,"%s\"",i?",":"");
                for(UINT j=0;j<stride;++j)fprintf(file,"%02x",unsigned(data[size_t(i)*stride+j]));
                fprintf(file,"\"");
            }
            fprintf(file,"]");buffer->Unlock();
        }
    }
    fprintf(file,",\"stream_result\":%lu}\n",static_cast<unsigned long>(hr));
    if(buffer)buffer->Release();fclose(file);
}
static void TraceGfxIndexedPrimitive(IDirect3DDevice8* device,D3DPRIMITIVETYPE type,UINT minimum,UINT vertices,UINT count) {
    IDirect3DIndexBuffer8* indices=nullptr;UINT base=0;
    device->GetIndices(&indices,&base);if(indices)indices->Release();
    TraceGfxPrimitive(device,type,base+minimum,count,nullptr,0,vertices);
}
#endif
