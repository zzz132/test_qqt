package dev.qqtang.spectator;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.util.*;

public class ProtocolTest {
    private static void require(boolean ok){if(!ok)throw new AssertionError();}
    private static byte[] marker(String signature,String value){byte[] data=(signature+value).getBytes(StandardCharsets.US_ASCII);ByteArrayOutputStream out=new ByteArrayOutputStream();out.write(255);out.write(216);out.write(255);out.write(239);out.write((data.length+2)>>8);out.write((data.length+2)&255);out.write(data,0,data.length);out.write(255);out.write(217);return out.toByteArray();}
    public static void main(String[] args)throws Exception{
        byte[] salt=new byte[16],nonce=new byte[32];for(int i=0;i<nonce.length;i++)nonce[i]=(byte)i;for(int i=0;i<salt.length;i++)salt[i]=(byte)(i+1);
        require(SpectatorProtocol.hex(SpectatorProtocol.proof("Qqt15test".toCharArray(),salt,210000,nonce,4294967295L)).equals(args[0]));
        byte[] valid=marker("QQTNAMES1\n","1,600,520,cceccab9");List<SpectatorProtocol.Name> names=SpectatorProtocol.names(valid);require(names.size()==1&&names.get(0).x==599&&names.get(0).y==519&&names.get(0).text.equals("天使"));
        require(SpectatorProtocol.names(marker("QQTNAMES1\n","1,601,1,61")).isEmpty());
        require(SpectatorProtocol.names(marker("QQTNAMES1\n","1,1,1,61;1,2,2,62")).isEmpty());
        require(SpectatorProtocol.names(marker("QQTNAMES1\n","1,1,1,00")).isEmpty());
        List<SpectatorProtocol.Player> players=SpectatorProtocol.roster(marker("QQTROSTER1\n","8,4294967295,cceccab9"));require(players.size()==1&&players.get(0).uin==4294967295L&&players.get(0).seat==8);
        require(SpectatorProtocol.roster(marker("QQTROSTER1\n","1,2,61;2,2,62")).isEmpty());
        byte[] raw={0,0,0,1,'W'};require(SpectatorProtocol.read(new DataInputStream(new ByteArrayInputStream(raw))).kind=='W');
        for(byte[] bad:new byte[][]{{0,0,0,0},{0,1,0,0},{0,0,0,1,'P'},{0,0,0,2,'W',1}}){boolean rejected=false;try{SpectatorProtocol.read(new DataInputStream(new ByteArrayInputStream(bad)));}catch(IOException e){rejected=true;}require(rejected);}
        System.out.println("Protocol tests passed: proof interoperability, bounded framing, GBK names, coordinates, duplicate rejection.");
    }
}
