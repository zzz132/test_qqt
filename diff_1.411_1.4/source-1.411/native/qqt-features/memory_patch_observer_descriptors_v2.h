#pragma once
#include <array>
#include <cstdint>
// Descriptor equality is not approval. Root must bind the exact built image
// AND this declaration in the signed catalog and explicit writer-role file.
namespace QqtMemoryPatchObserverV2 {
inline constexpr char FeaturesDefaultCoverageSHA256[]="391ec29f25e7f53e4dc2c1a48227c3344f143409a4268e56700cd583f5c05c59";
inline constexpr std::array<uint32_t,17> FeaturesDefaultWriters{{1,3,4,5,6,7,8,9,10,11,12,13,14,15,16,24,27}};
inline constexpr char FeaturesPredictorCoverageSHA256[]="0cf3a8ae1b3e50ce53484684daa72853ea1c615d6f84aeb6a9928321dda289b6";
// Writer 29 (NPC scheduler callsites 0x5C8AE6 / 0x5C8B56, width 5, module 1)
// was added for the 64 Hz NPC scheduler gate. Root must review and bind the
// exact compiled image, writer-policy catalog and coverage digest for this
// 25-writer closure before release. The observer records writes passively;
// this declaration is not an approval or an enforcement gate.
inline constexpr std::array<uint32_t,25> FeaturesPredictorWriters{{1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,24,25,26,27,28,29}};
inline constexpr char ScaleCoverageSHA256[]="8c6d2db6b7590dd8b2420b19e4e293d380df1e3f422ff07c0c174eb1c170880d";
inline constexpr std::array<uint32_t,4> ScaleWriters{{20,21,22,23}};
} // namespace QqtMemoryPatchObserverV2
