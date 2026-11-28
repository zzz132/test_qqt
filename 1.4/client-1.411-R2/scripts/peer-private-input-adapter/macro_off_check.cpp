// Macro-off proof for the QA header: without QQT_PRIVATE_INPUT_QA the header
// must declare nothing.  This translation unit is compiled without the macro.
#include "qqt_private_input_qa.h"

#ifndef QQT_PRIVATE_INPUT_QA_DISABLED
#error "qqt_private_input_qa.h must be inert without QQT_PRIVATE_INPUT_QA"
#endif

int main() {
    return 0;
}
