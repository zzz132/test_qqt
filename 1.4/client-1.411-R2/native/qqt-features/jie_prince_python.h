#pragma once
static PyObject* jiePrinceView(PyObject*, PyObject*) {
    void* game = supported ? field<void*>(clientLayer(), 0x7d4) : nullptr;
    auto view = QqtJiePrinceNative::presentation(game);
    std::string warnings;
    if (QqtGoldenPrinceNative::scope(game) && !QqtGoldenPrinceNative::round.dead) {
        const auto now = QqtGoldenPrinceNative::clock(game);
        warnings = QqtGoldenPrinceNative::round.warnings.view(now, QqtJiePrinceNative::SkillWarnings::Inner);
        QqtGoldenPrinceNative::round.glueNotice.append(view.notices, now);
    } else if (QqtJiePrinceNative::scope(game) && !QqtJiePrinceNative::round.dead)
        warnings = QqtJiePrinceNative::round.warnings.view(QqtJiePrinceNative::clock(game), 0);
    return buildValue("(sss)", view.labels.c_str(), view.notices.c_str(), warnings.c_str());
}
