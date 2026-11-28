#pragma once
#include <cstdint>
#include <cstddef>
#include <string>
#include <vector>
namespace QqtMemoryCommand {
inline bool Hex(const std::string& s,size_t count){
    if(s.size()!=count)return false;
    for(char c:s)if(!((c>='0'&&c<='9')||(c>='a'&&c<='f')))return false;
    return true;
}
inline bool Number(const std::string& s,bool nonzero=false){
    if(s.empty()||s.size()>10||(s.size()>1&&s[0]=='0'))return false;
    uint64_t n=0;for(char c:s){if(c<'0'||c>'9')return false;n=n*10+unsigned(c-'0');if(n>UINT32_MAX)return false;}
    return !nonzero||n!=0;
}
inline bool HexWord(const std::string& s){return !s.empty()&&s.size()<=8&&Hex(s,s.size());}
inline bool Allowed(const char* input){
    if(!input)return false;
    size_t n=0;
    while(input[n]){if(n>=500||input[n]<' '||input[n]>=127)return false;++n;}
    std::string text(input,n);std::vector<std::string> t;size_t start=0;
    for(;;){const auto end=text.find(' ',start);t.push_back(text.substr(start,end-start));
        if(t.back().empty()||t.size()>16)return false;
        if(end==std::string::npos)break;
        start=end+1;
    }
    if(t.size()<3||t[0]!="/qqt")return false;
    if(t[1]=="integrity15"){
        if(t[2]=="scope")return t.size()==6&&Number(t[3],true)&&Hex(t[4],32)&&Hex(t[5],64);
        if(t[2]=="ready")return t.size()==15&&Hex(t[3],64)&&Hex(t[4],32)&&Number(t[5],true)&&Number(t[6])&&Number(t[7])&&
            Hex(t[8],64)&&HexWord(t[9])&&HexWord(t[10])&&Hex(t[11],64)&&HexWord(t[12])&&HexWord(t[13])&&Hex(t[14],64);
        if(t[2]=="report")return t.size()==11&&Hex(t[3],32)&&Number(t[4],true)&&Number(t[5])&&Number(t[6])&&Number(t[7],true)&&
            Hex(t[8],4)&&t[8][0]<'8'&&Hex(t[9],30)&&Hex(t[10],64);
        return false;
    }
    if(t[1]=="memorywindow"&&t[2]=="v2"&&t.size()>=4){
        if(t[3]=="ready")return t.size()==12&&Hex(t[4],64)&&Hex(t[5],64)&&Hex(t[6],64)&&Hex(t[7],32)&&Number(t[8],true)&&Number(t[9])&&Number(t[10])&&Hex(t[11],64);
        if(t[3]=="report")return t.size()==13&&Hex(t[4],32)&&Number(t[5],true)&&Number(t[6])&&Number(t[7])&&Number(t[8],true)&&
            (t[9]=="ok"||t[9]=="module_unknown"||t[9]=="profile_unverified"||t[9]=="window_unreadable")&&Hex(t[10],5)&&t[10][0]<'2'&&Hex(t[11],116)&&Hex(t[12],64);
        return false;
    }
    if(t[1]!="memorywindow"||t[2]!="v1"||t.size()<4)return false;
    if(t[3]=="ready")return t.size()==14&&Hex(t[4],64)&&Hex(t[5],64)&&Hex(t[6],32)&&Number(t[7],true)&&Number(t[8])&&Number(t[9])&&
        Hex(t[10],64)&&HexWord(t[11])&&HexWord(t[12])&&Hex(t[13],64);
    if(t[3]=="report")return t.size()==13&&Hex(t[4],32)&&Number(t[5],true)&&Number(t[6])&&Number(t[7])&&Number(t[8],true)&&
        (t[9]=="ok"||t[9]=="module_unknown"||t[9]=="profile_unverified"||t[9]=="window_unreadable")&&Hex(t[10],1)&&Hex(t[11],32)&&Hex(t[12],64);
    return false;
}
}
