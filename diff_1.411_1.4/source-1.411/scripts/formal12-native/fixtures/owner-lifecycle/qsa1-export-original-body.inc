extern "C" __declspec(dllexport) DWORD __stdcall QqtInstallAdventureSession(void* material) {
    if (!material) { QqtMemoryRuntime::CloseMaterial(); return 0; }
    auto copy = *static_cast<QqtAdventureSecurity::SessionMaterial*>(material);
    SecureZeroMemory(material, sizeof(copy));
    if (!identifyClient()) { QqtMemoryRuntime::CloseMaterial(); SecureZeroMemory(&copy, sizeof(copy)); return 0; }
    auto& hooks = QqtAdventureSecurity::NativeHooks::Instance();
#ifdef QQT_ADVENTURE_SECURITY_TEST
    const DWORD result = hooks.Install(adventureFixtureClient) && hooks.adapter.SetSession(copy) ? 1 : 0;
#else
    const DWORD result = hooks.Install() && hooks.adapter.SetSession(copy) &&
        QqtUDPRecovery::Hooks::Instance().Install() && QqtUDPRecovery::Hooks::Instance().SetSession(copy) ? 1 : 0;
    if (result) QqtUDPRecovery::Retransmit::Instance().Install();
#endif
    QqtMemoryRuntime::InstallSession(copy,result!=0);
    SecureZeroMemory(&copy, sizeof(copy));
    return result;
}
