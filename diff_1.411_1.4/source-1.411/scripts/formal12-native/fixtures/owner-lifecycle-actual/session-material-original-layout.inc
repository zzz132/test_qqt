#pragma pack(push, 1)
struct SessionMaterial {
    uint32_t magic;
    uint32_t uin;
    unsigned char key[32];
    unsigned char identity[16];
};
#pragma pack(pop)
static_assert(sizeof(SessionMaterial) == 56, "local session bridge layout changed");
