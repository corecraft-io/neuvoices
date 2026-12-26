#include <stdint.h>
#include <stddef.h>

#include "neutts.h"

extern int goOnAudio(const float *samples, size_t n_samples, uintptr_t ctx);
extern void goOnWord(int index, const char *text, double start_s, double end_s, uintptr_t ctx);

int audio_trampoline(const float *samples, size_t n_samples, void *user) {
    return goOnAudio(samples, n_samples, (uintptr_t)user);
}

void word_trampoline(int index, const char *text, double start_s, double end_s, void *user) {
    goOnWord(index, text, start_s, end_s, (uintptr_t)user);
}

neutts_status neutts_stream_words_call(neutts_model *model, const neutts_voice *voice, const char *text,
                                       const char *language, uint64_t seed, uintptr_t ctx,
                                       neutts_audio **out_audio) {
    return neutts_synthesize_stream_words(model, voice, text, language, seed, audio_trampoline, word_trampoline,
                                          (void *)ctx, out_audio);
}
