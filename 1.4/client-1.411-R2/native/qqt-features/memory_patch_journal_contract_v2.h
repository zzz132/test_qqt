#pragma once
#include "memory_patch_roles_v2.h"
#include "memory_patch_observer_v2.h"

// Shared by the actual Win32 replay path and the portable counterexample.
// This validates recorded facts only. It does not inspect addresses, certify a
// current module, or turn a role declaration into a live patch witness.
namespace QqtMemoryWindowV2 {
namespace PatchJournal=QqtMemoryPatchObserverV2;

inline bool JournalEntryShape(const PatchJournal::Entry& entry,
    const PatchJournal::Snapshot& state,const PatchJournal::Api& api){
    const auto& target=entry.target;
    if(!api.writerCount||api.writerCount>api.writerIDs.size()||
       !entry.writer||!entry.revision||entry.revision>state.epoch||
       !entry.observedWrites||entry.observedWrites>state.started||entry.reserved||target.reserved||
       !entry.desiredSize||entry.desiredSize!=target.width||target.width>entry.desired.size()||
       (target.flags&~uint32_t(PatchJournal::Measured|PatchJournal::Image|PatchJournal::NonExecutable|PatchJournal::OwnedPrivate))||
       !(target.flags&PatchJournal::Measured)||
       !PatchJournal::BoundedRange(target.address,target.width,target.allocationBase,target.allocationSize))return false;
    const bool image=(target.flags&PatchJournal::Image)!=0;
    const bool privateOwned=(target.flags&PatchJournal::OwnedPrivate)!=0;
    if(image==privateOwned||(entry.state!=PatchJournal::Applied&&entry.state!=PatchJournal::Retired))return false;
    if(image){
        if(entry.state==PatchJournal::Retired||target.allocationGeneration||
           !target.imageSize||target.allocationSize!=target.imageSize)return false;
    }else if(!target.allocationGeneration||target.allocationGeneration>entry.revision||
             target.imageSize||target.imageTimestamp)return false;
    return true;
}

inline bool CanonicalJournalEntry(const PatchJournal::Entry& entry,
    const PatchJournal::Snapshot& state,const PatchJournal::Api& api,
    const PatchRoles& roles,uint32_t component){
    if(!component||!JournalEntryShape(entry,state,api))return false;
    // LoadObserver already checks the entire API list against the signed role.
    // Retired entries must nevertheless pass this same writer-membership test.
    if(!std::binary_search(api.writerIDs.begin(),api.writerIDs.begin()+api.writerCount,entry.writer))return false;
    for(size_t i=entry.desiredSize;i<entry.desired.size();++i)if(entry.desired[i])return false;
    const auto owner=std::find_if(roles.components.begin(),roles.components.end(),
        [component](const PatchComponentRole& role){return role.id==component&&role.observerABI==2;});
    if(owner==roles.components.end())return false;
    const bool privateOwned=(entry.target.flags&PatchJournal::OwnedPrivate)!=0;
    const bool authorized=std::any_of(roles.writers.begin(),roles.writers.end(),
        [&](const PatchRegistry::WriterPolicy& policy){
            return policy.component==component&&policy.writer==entry.writer&&
                (privateOwned?(policy.kind==PatchRegistry::TargetKind::OwnedPrivateAllocation&&
                    !policy.module&&!policy.rva&&!policy.width):
                    (policy.kind==PatchRegistry::TargetKind::ImageRange||policy.kind==PatchRegistry::TargetKind::NonExecutableImage));
        });
    // Retirement waives only the live-memory/postcondition read. It never
    // removes an undeclared writer, a missing private-allocation policy, or
    // noncanonical unused bytes from the observer's historical evidence.
    return authorized;
}
} // namespace QqtMemoryWindowV2
