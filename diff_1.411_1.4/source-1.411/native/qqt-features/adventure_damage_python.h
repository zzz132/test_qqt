#pragma once
// Included only after the existing Python 2.3 API pointers and supported flag.
// Configuration and ACKs enter through the authenticated native notice handler;
// these methods only inspect, transport, or explicitly abandon the local scope.
static PyObject* adventureDamageStatus(PyObject*, PyObject*) {
    QqtAdventureDamage::StatusView state{};
    state.schema = 0;
    if (supported && QqtAdventureDamage::Install() && QqtAdventureNotices::Install())
        state = QqtAdventureDamage::GetStatus();
    return buildValue("(kkkkkkkkkkkk)",
        static_cast<unsigned long>(state.schema), static_cast<unsigned long>(state.gameID),
        static_cast<unsigned long>(state.mapID), static_cast<unsigned long>(state.rule),
        static_cast<unsigned long>(state.online), static_cast<unsigned long>(state.arbitrator),
        static_cast<unsigned long>(state.ready), static_cast<unsigned long>(state.armed),
        static_cast<unsigned long>(state.lastSequence), static_cast<unsigned long>(state.flags),
        static_cast<unsigned long>(state.pending), static_cast<unsigned long>(state.sealed));
}
static PyObject* adventureDamagePoll(PyObject*, PyObject*) {
    char command[500]{};
    if (supported && QqtAdventureDamage::Install() && QqtAdventureNotices::Install() &&
        QqtAdventureDamage::Poll(command, sizeof(command)))
        return buildValue("s", command);
    return buildValue("s", "");
}
static PyObject* adventureDamageAbort(PyObject*, PyObject*) {
    QqtAdventureDamage::Abort();
    return integer(1);
}
#define QQT_ADVENTURE_DAMAGE_METHODS \
    {"adventure_damage_status", adventureDamageStatus, 1, "Read bounded ordinary-adventure damage audit status."}, \
    {"adventure_damage_poll", adventureDamagePoll, 1, "Read one paced private control; only authenticated ACK consumes it."}, \
    {"adventure_damage_abort", adventureDamageAbort, 1, "Abandon the previous account audit without forging completion."},
