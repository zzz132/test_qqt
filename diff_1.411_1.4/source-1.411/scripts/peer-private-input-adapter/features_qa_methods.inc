#ifdef QQT_PRIVATE_INPUT_QA
static void* qqtPrivateInputQaManager() {
    return reinterpret_cast<void*>(practice_checkpoint::kLayer +
                                   practice_checkpoint::kOffInputManager);
}

static PyObject* qqtPrivateInputQaArmPy(PyObject*, PyObject* args) {
    int mask = 0, ttl = 0, actor = 0;
    if (!parse(args, "iii", &mask, &ttl, &actor)) return nullptr;
    const uint32_t now = GetTickCount();
    void* manager = qqtPrivateInputQaManager();
    uint8_t codes[32] = {};
    const bool codesValid = practiceInputCodes(manager, codes);
    const auto context =
        qqt_private_input_qa_native::buildContext(manager, false, codes, codesValid);
    auto& adapter = qqt_private_input_qa_native::adapter;
    auto code = adapter.arm(static_cast<uint32_t>(mask), static_cast<uint32_t>(ttl),
                            static_cast<uint32_t>(actor), now, context);
    if (code == qqt_private_input_qa::Code::Ok && !installPracticeInputPoll()) {
        adapter.cancel();
        code = qqt_private_input_qa::Code::NotInstalled;
    }
    const auto status = adapter.status(now, context);
    return buildValue("(iiiiii)",
                      code == qqt_private_input_qa::Code::Ok ? 1 : 0,
                      static_cast<int>(code), static_cast<int>(status.sequence),
                      status.active ? 1 : 0, static_cast<int>(status.remainingMs),
                      g_inputPollInstalled ? 1 : 0);
}

static PyObject* qqtPrivateInputQaStatusPy(PyObject*, PyObject*) {
    const uint32_t now = GetTickCount();
    void* manager = qqtPrivateInputQaManager();
    uint8_t codes[32] = {};
    const bool codesValid = practiceInputCodes(manager, codes);
    const auto context = qqt_private_input_qa_native::buildContext(
        manager, qqt_private_input_qa_native::windowKnown(), codes, codesValid);
    const auto status = qqt_private_input_qa_native::adapter.status(now, context);
    const uint32_t packed =
        codesValid ? qqt_private_input_qa_native::packedCodes(codes) : 0;
    return buildValue("(iiiiiiiiiiiiiiiiiiiiiii)",
                      g_inputPollInstalled ? 1 : 0,
                      status.armed ? 1 : 0,
                      status.active ? 1 : 0,
                      status.releasePending ? 1 : 0,
                      static_cast<int>(status.lastCode),
                      static_cast<int>(status.contextCode),
                      status.sameBinding ? 1 : 0,
                      static_cast<int>(status.sequence),
                      static_cast<int>(status.mask),
                      static_cast<int>(status.ttlMs),
                      static_cast<int>(status.expectedActorId),
                      static_cast<int>(status.actorId),
                      static_cast<int>(status.uiThreadId),
                      static_cast<int>(status.sceneGeneration & 0xffffffffu),
                      static_cast<int>((status.sceneGeneration >> 32) & 0xffffffffu),
                      static_cast<int>(status.remainingMs),
                      static_cast<int>(status.refusals),
                      static_cast<int>(status.releases),
                      static_cast<int>(status.samples),
                      static_cast<int>(status.zeroSamples),
                      static_cast<int>(status.armClock),
                      static_cast<int>(status.lastPollClock),
                      static_cast<int>(packed));
}

#endif
