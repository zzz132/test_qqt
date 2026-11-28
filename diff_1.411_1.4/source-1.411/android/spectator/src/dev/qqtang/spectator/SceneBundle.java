package dev.qqtang.spectator;
import android.content.res.AssetManager;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.util.*;

/** Optional verified material pack. Missing/new material arrives from the host. */
final class SceneBundle {
    private final AssetManager files;
    private final Set<String> index=new LinkedHashSet<>();
    SceneBundle(AssetManager files)throws IOException{
        this.files=files;
        try(InputStream in=files.open("scene/index.txt")){
            String text=SpectatorApi.readText(in,128*65);
            for(String id:text.split("\r?\n")){if(id.isEmpty())continue;if(!id.matches("[0-9a-f]{64}")||index.size()>=128||!index.add(id))throw new IOException("安装包素材索引错误");}
        }catch(FileNotFoundException optional){}
    }
    String have(){return String.join(",",index);}
    SceneProtocol.Asset load(String id)throws Exception{
        if(!index.contains(id))return null;
        try(InputStream in=files.open("scene/"+id+".z");ByteArrayOutputStream out=new ByteArrayOutputStream()){
            byte[] block=new byte[8192];int n;
            while((n=in.read(block))!=-1){if(out.size()+n>SceneProtocol.MAX_ASSET)throw new IOException("安装包素材过大");out.write(block,0,n);}
            SceneProtocol.Asset asset=SceneProtocol.asset(out.toByteArray());if(!asset.id.equals(id))throw new IOException("安装包素材校验失败");return asset;
        }
    }
}
