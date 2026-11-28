#include <winsock2.h>
#include <windows.h>
#include <cstdio>
#include <string>
int wmain(int argc,wchar_t**argv){
 if(argc!=2)return 2;
 std::wstring root=argv[1];
 for(const auto*name:{L"vqqsdl.dll",L"TenQQt.dll"}){
  if(!LoadLibraryExW((root+L"\\"+name).c_str(),nullptr,LOAD_WITH_ALTERED_SEARCH_PATH))return 3;
 }
 WSADATA w{};if(WSAStartup(MAKEWORD(2,2),&w))return 4;
 SOCKET s=socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP);
 sockaddr_in a{};a.sin_family=AF_INET;a.sin_addr.s_addr=htonl(INADDR_LOOPBACK);
 if(s==INVALID_SOCKET||bind(s,reinterpret_cast<sockaddr*>(&a),sizeof(a)))return 5;
 int len=sizeof(a);if(getsockname(s,reinterpret_cast<sockaddr*>(&a),&len))return 6;
 std::printf("READY %u\n",unsigned(ntohs(a.sin_port)));std::fflush(stdout);
 std::getchar();closesocket(s);WSACleanup();return 0;
}
