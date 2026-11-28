package dev.qqtang.spectator;
import java.io.*;
import java.nio.*;
import java.nio.file.*;
import java.util.*;
import java.util.zip.DeflaterOutputStream;

/** Uses real GFX fixtures and the exact decoder compiled into the APK. */
public final class SceneProtocolTest {
    static void require(boolean value){if(!value)throw new AssertionError();}
    static byte[] zip(byte[] raw)throws IOException{ByteArrayOutputStream out=new ByteArrayOutputStream();try(DeflaterOutputStream z=new DeflaterOutputStream(out)){z.write(raw);}return out.toByteArray();}
    static void reject(byte[] data,boolean asset)throws Exception{boolean rejected=false;try{if(asset)SceneProtocol.asset(data);else SceneProtocol.frame(data);}catch(Exception expected){rejected=true;}require(rejected);}
    public static void main(String[] args)throws Exception{
        Path fixture=Paths.get(args[0]);Map<String,SceneProtocol.Asset> assets=new HashMap<>();int frames=0;
        try(DirectoryStream<Path> files=Files.newDirectoryStream(fixture.resolve("scene-assets"),"*.z")){
            for(Path path:files){byte[] encoded=Files.readAllBytes(path);SceneProtocol.Asset asset=SceneProtocol.asset(encoded);require(path.getFileName().toString().equals(asset.id+".z"));assets.put(asset.id,asset);
                reject(Arrays.copyOf(encoded,encoded.length-1),true);byte[] extra=Arrays.copyOf(encoded,encoded.length+1);reject(extra,true);
                byte[] raw=SceneProtocol.inflate(encoded,SceneProtocol.MAX_ASSET);raw[44]^=1;reject(zip(raw),true);
            }
        }
        try(DirectoryStream<Path> files=Files.newDirectoryStream(fixture,"scene-*.z")){
            for(Path path:files){byte[] encoded=Files.readAllBytes(path);SceneProtocol.Frame frame=SceneProtocol.frame(encoded);require(frame.sequence>0&&frame.commands.size()>1&&assets.keySet().containsAll(frame.assets));boolean right=false;
                for(SceneProtocol.Command c:frame.commands)if(c.kind==1)for(int at=0;at<c.vertices.length;at+=9)if(c.vertices[at]>620)right=true;
                require(right);frames++;reject(Arrays.copyOf(encoded,encoded.length-1),false);byte[] raw=SceneProtocol.inflate(encoded,SceneProtocol.MAX_FRAME);ByteBuffer.wrap(raw).order(ByteOrder.LITTLE_ENDIAN).putShort(8,(short)600);reject(zip(raw),false);
                raw=SceneProtocol.inflate(encoded,SceneProtocol.MAX_FRAME);raw[raw.length-1]=(byte)255; // color is valid; verify schema rejection with excess data instead.
                reject(zip(Arrays.copyOf(raw,raw.length+1)),false);
            }
        }
        require(frames>=3&&assets.size()>1);List<SpectatorProtocol.Name> names=SpectatorProtocol.nameRows("1,600,520,cceccab9",true);require(names.size()==1&&names.get(0).x==607&&names.get(0).y==539);
        System.out.println("Scene protocol passed: "+assets.size()+" native assets, "+frames+" complete frames, right-side vertices, hash/bounds/truncation validation.");
    }
}
