#pragma once
#include "item_hotkeys.h"

static PyObject* itemKeysReady(PyObject*, PyObject*) {
    return integer(QqtItemKeys::Install());
}
static PyObject* itemKeysDisabled(PyObject*, PyObject*) {
    return integer(QqtItemKeys::Mask());
}
static PyObject* itemKeysDisable(PyObject*, PyObject* args) {
    int mask = 0;
    if (!parse(args, "i", &mask)) return nullptr;
    return integer(QqtItemKeys::SetMask(mask));
}
#define QQT_ITEM_KEYS_METHODS \
    {"item_keys_ready", itemKeysReady, 1, "Whether the four extra item actions are supported."}, \
    {"item_keys_disabled", itemKeysDisabled, 1, "Disabled extra item keys: Z=1, X=2, C=4, Ctrl=8."}, \
    {"item_keys_disable", itemKeysDisable, 1, "Save the four independent switches; primary key bindings are unchanged."},
