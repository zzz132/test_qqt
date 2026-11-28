NUA1 native archive wire component

Pure fixed-format C++17 header, deliberately not installed into a game or a
sender. The matching Go parser/assembler is internal/game/nativeupload.

NUA1 v1 is a 208-byte big-endian header, 0..32768 body bytes and a raw 32-byte
session MAC (maximum 33008). The exact current login identity and trusted Scope
are independent inputs. Native epoch and server stage epoch are different.
ItemSeed=0 is valid when known; missing identity/epoch is never filled in.

The host supplies synchronous sign/verify/SHA callbacks. It owns the existing
login capability, account/socket generation, revocation gate, bounded ingress,
borrowed-buffer lifetime and exception handling. No key registry, key getter,
network call, worker, clock, compression or native game hook exists here.

Successful decode means authenticated wire bytes, not real native origin or
application. An authenticated digest contradiction returns Conflict with the
borrowed evidence body. SourceEnd/ApplyEnd wire decode grants no witness; the
Go assembler rejects unknown witness adapters. ArchiveReceived means bytes.

The test uses only public synthetic A5*32 material, identity {1,0,...}, standard
Windows BCrypt and Python hmac vectors. Run from the repository with:
  python scripts/test-native-archive-wire.py --toolchain LLVM_MINGW_BIN --out NEW_OWNED_OUTPUT_DIRECTORY
Both x86 and x64 inert helpers are created with no window, use no socket, and
never load/attach Client.exe or read real account material. Compiler, exact
inputs, import list, commands, fixtures and actual checks are retained in out.

Root author CNG cases and actual Go SecureNextMapSession API interchange used
synthetic sessions only. No real login handshake, production registration,
actual transport, complete PVE reconstruction, native teardown or score
acceptance is claimed by this component or these fixtures.
