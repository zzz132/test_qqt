// Exact wire verification of the Go ordinary-recovery matrix, in a separate
// x86 CNG process. No game DLL, scene, Winsock hook, account or network access.
#include "relay_compression.h"
#include <iostream>
#include <sstream>
#include <string>
using namespace QqtRelayCompression;

namespace {
Bytes Unhex(const std::string& value) {
    if (value == "-") return {};
    if (value.empty() || value.size() % 2 || value.size() > 2048) throw "invalid hex length";
    Bytes out;
    for (size_t at = 0; at < value.size(); at += 2) {
        unsigned byte = 0;
        for (size_t n = 0; n < 2; ++n) {
            const char c = value[at + n];
            unsigned digit = 0;
            if (c >= '0' && c <= '9') digit = unsigned(c - '0');
            else if (c >= 'a' && c <= 'f') digit = unsigned(c - 'a') + 10;
            else throw "invalid hex digit";
            byte = byte * 16 + digit;
        }
        out.push_back(static_cast<unsigned char>(byte));
    }
    return out;
}
}

int main() {
    size_t count = 0, compressed = 0, raw = 0;
    try {
        std::string line;
        while (std::getline(std::cin, line)) {
            if (line.empty() || line.size() > 6144 || count >= 100000) throw "corpus bound";
            std::istringstream fields(line);
            std::string wireText, expectedText, keyText, helloText, extra;
            if (!(fields >> wireText >> expectedText >> keyText >> helloText) || (fields >> extra)) throw "invalid corpus fields";
            const Bytes wire = Unhex(wireText), expected = Unhex(expectedText);
            if (wire.empty() || expected.empty()) throw "empty datagram";
            if (wire.size() >= 4 && std::memcmp(wire.data(), "QRZ1", 4) == 0) {
                const Bytes keyBytes = Unhex(keyText), helloBytes = Unhex(helloText);
                Key login{}, dataKey{};
                if (keyBytes.size() != login.size()) throw "bad synthetic key";
                std::copy(keyBytes.begin(), keyBytes.end(), login.begin());
                Control hello;
                if (!OpenControl(helloBytes.data(), helloBytes.size(), login, hello) || hello.kind != Hello) throw "bad signed context";
                if (!DeriveDataKey(hello, login, dataKey)) throw "context derivation failed";
                Bytes decoded;
                const bool ok = OpenData(wire.data(), wire.size(), dataKey, decoded);
                SecureZeroMemory(login.data(), login.size());
                SecureZeroMemory(dataKey.data(), dataKey.size());
                if (!ok || decoded != expected) throw "x86 native wire mismatch";
                ++compressed;
            } else {
                if (keyText != "-" || helloText != "-" || wire != expected) throw "raw fallback mismatch";
                ++raw;
            }
            if (QqtRelayCodec::Detail::Checksum(expected) != 0) throw "native checksum mismatch";
            ++count;
        }
        if (!count || !compressed || !raw) throw "empty or incomplete mixed corpus";
        std::cout << "{\"exact_datagrams\":" << count << ",\"compressed\":" << compressed
                  << ",\"raw\":" << raw << ",\"game_scene_executed\":false}\n";
        return 0;
    } catch (const char* error) {
        std::cerr << "recovery corpus row " << count << ": " << error << '\n';
        return 1;
    }
}
