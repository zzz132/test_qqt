#pragma once
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
// The vendored Wine/MinGW declarations describe the original Direct3D 8 ABI.
// Keep them unmodified; these two spelling aliases allow MSVC builds.
#ifndef __MSABI_LONG
#define __MSABI_LONG(x) x##L
#endif
typedef BOOL WINBOOL;
#include "third_party/d3d8.h"

