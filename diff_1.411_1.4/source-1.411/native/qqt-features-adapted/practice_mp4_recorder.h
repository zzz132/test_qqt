#pragma once
// Practice-mode local MP4 recorder (video only).
//
// Contract:
//   * Start() opens <install dir>\practice-videos and begins a recording. It is
//     asynchronous: it returns 1 as soon as the recording is accepted, the
//     worker opens Media Foundation and the encoder meanwhile, and any failure
//     appears in the status (QQT_MP4_ERROR + error text). The 60 Hz timeline
//     origin is the Start() call itself.
//   * QqtPracticeMp4Request() is called on the Present thread once per frame
//     while the record button is active (RECORDING or STARTING). It grants a
//     slot only on a fixed 60 Hz deadline (qpc0 + round(slot*qpf/60)), so a
//     64 fps Present loop still yields 60 distinct pictures per second and an
//     idle/inactive recorder never locks a D3D surface.
//   * Submit() copies one BGRA frame (top-down rows, stride in bytes) of the
//     granted slot into a small bounded queue. Nothing is read back, converted,
//     encoded or written on the Present thread. Every frame keeps its sample
//     QPC; Mark/Rewind/Stop keep their call QPC.
//   * Mark()/Rewind() implement the F5 anchor + F9 success trim in submission
//     order (one bounded FIFO, control items never dropped). Mark drains the
//     encoder and anchors at the real end-of-spool offset, then restarts the
//     encoder with a forced IDR. Rewind truncates only the post-anchor segment
//     and continues the timeline without the discarded wall-clock span.
//   * Stop() enqueues the pause in order; Finalize + H264 remux happen on the
//     worker, padding the tail to the pause's 60 Hz boundary. The MP4 appears
//     atomically; existing files are never overwritten.
//   * No audio in this round.
//
// This round deliberately has no UI target: the file is a local 60 fps MP4 of
// the actual game image (the caller passes the full native game area, never a
// spectator-compressed 600x520 wire, never a desktop grab).
#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

#define QQT_MP4_WIDTH 1200
#define QQT_MP4_HEIGHT 900
#define QQT_MP4_FPS 60
#define QQT_MP4_QUEUE_FRAMES 4

enum {
    QQT_MP4_IDLE = 0,
    QQT_MP4_RECORDING = 1,
    QQT_MP4_FINALIZING = 2,
    QQT_MP4_ERROR = 3,
    QQT_MP4_READY = 4,
    QQT_MP4_STARTING = 5   /* accepted, worker still opening MF/encoder */
};

typedef struct QqtPracticeMp4Status {
    int state;                  /* QQT_MP4_* */
    int frames_submitted;       /* Submit() accepted */
    int frames_encoded;         /* H264 samples kept (after rewinds) */
    int frames_dropped;         /* queue overflow, newest kept */
    int anchors;                /* Mark() anchors used */
    int rewinds;                /* successful Rewind() calls */
    int keyframes;
    unsigned long long elapsed_ms;
    unsigned long long bytes;   /* final MP4 size */
    wchar_t last_path[520];
    char error[256];
} QqtPracticeMp4Status;

/* install_dir is the game install root; output goes to <install>/practice-videos.
 * Start is asynchronous and returns 1 when the recording was accepted (state
 * becomes STARTING, then RECORDING); a busy recorder returns 0. Request grants
 * one 60 Hz slot per call; Submit must follow the matching accepted Request. */
#ifdef QQT_MP4_STATIC
int  QqtPracticeMp4Start(const wchar_t* install_dir);
void QqtPracticeMp4Stop(void);
int  QqtPracticeMp4Request(void);
int  QqtPracticeMp4Submit(const void* bgra, int width, int height, int stride);
void QqtPracticeMp4Mark(void);
int  QqtPracticeMp4Rewind(void);
void QqtPracticeMp4GetStatus(QqtPracticeMp4Status* out);
int  QqtPracticeMp4FlushForExit(unsigned timeout_ms);
#else
__declspec(dllexport) int  QqtPracticeMp4Start(const wchar_t* install_dir);
__declspec(dllexport) void QqtPracticeMp4Stop(void);
__declspec(dllexport) int  QqtPracticeMp4Request(void);
__declspec(dllexport) int  QqtPracticeMp4Submit(const void* bgra, int width, int height, int stride);
__declspec(dllexport) void QqtPracticeMp4Mark(void);
__declspec(dllexport) int  QqtPracticeMp4Rewind(void);
__declspec(dllexport) void QqtPracticeMp4GetStatus(QqtPracticeMp4Status* out);
__declspec(dllexport) int  QqtPracticeMp4FlushForExit(unsigned timeout_ms);
#endif

#ifdef __cplusplus
}
#endif
