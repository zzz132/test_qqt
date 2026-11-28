// Reads only generated TEXT fixtures. Labels below are synthetic metadata,
// never a measurement or signature approval of a native executable.
#include "memory_patch_roles_v2.h"
#include <fstream>
#include <iostream>
#include <sstream>

int main(int argc,char** argv){
    if(argc!=3)return 2;
    std::ifstream roleFile(argv[1],std::ios::binary),catalogFile(argv[2],std::ios::binary);
    if(!roleFile||!catalogFile)return 3;
    std::ostringstream roleBuffer,catalogBuffer;roleBuffer<<roleFile.rdbuf();catalogBuffer<<catalogFile.rdbuf();
    QqtMemoryWindowV2::Catalog catalog;QqtMemoryWindowV2::PatchRoles roles;
    const bool catalogOK=QqtMemoryWindowV2::ParseCatalog(catalogBuffer.str(),catalog);
    const bool rolesOK=catalogOK&&QqtMemoryWindowV2::ParsePatchRoles(roleBuffer.str(),catalog,roles);
    const bool canonical=rolesOK&&QqtMemoryWindowV2::CanonicalPatchRoles(roles,catalog)==roleBuffer.str();
    std::cout<<"{\"catalog_parse\":"<<catalogOK<<",\"roles_parse\":"<<rolesOK
        <<",\"canonical_round_trip\":"<<canonical<<",\"synthetic_text_only\":true}\n";
    return canonical?0:23;
}
