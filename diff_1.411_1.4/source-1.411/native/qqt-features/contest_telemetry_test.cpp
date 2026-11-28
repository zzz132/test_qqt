#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <cassert>
#include <cstring>
#include <cstdio>
struct PyObject{};
static int parse(PyObject*,const char*,...){return 0;}
static PyObject* integer(long){return nullptr;}
static PyObject* buildValue(const char*,...){return nullptr;}
#include "contest_telemetry.h"
int main() {
    using namespace QqtContest;
    assert(!ValidID("../unsafe"));assert(ValidID("0123456789abcdef0123456789abcdef"));
    Set("0123456789abcdef0123456789abcdef",2);
    Record(15,35500);Record(30,123);
    Hit hit{};assert(Peek(hit) && hit.sequence==1 && hit.tick==15 && hit.damage==35500);
    Ack(2);assert(Peek(hit) && hit.sequence==1); // Ack cannot discard a different hit.
    Ack(1);assert(Peek(hit) && hit.sequence==2);
    Ack(1);assert(Peek(hit) && hit.sequence==2); // Duplicate ack is harmless.
    Ack(2);assert(!Peek(hit));assert(Get().total==35623);
    Set("0123456789abcdef0123456789abcdef",2);assert(Get().sequence==2); // Reconnect doesn't reset identity.
    Set("fedcba9876543210fedcba9876543210",1);Record(40,100);assert(!Peek(hit) && Get().sequence==0);
    Set("fedcba9876543210fedcba9876543210",2);
    for(unsigned i=0;i<8193;++i)Record(i,1);
    assert(Get().overflow && Get().hits.size()==8192 && Get().total==8192);
    Set("",0);assert(!Peek(hit));Record(1,100);assert(!Peek(hit));
    std::puts("PASS: unique damage, ordered acknowledgements, reconnect, new run, bounded overflow, ordinary mode");
}
