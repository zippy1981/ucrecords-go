// ucr-embed: turns a question into a vector with llama.cpp, for ucr's vector and hybrid search.
//
// ucr starts it, writes a request to its stdin and reads the reply from its stdout, one JSON object
// per line (the protocol is described in internal/embed/helper.go):
//
//     {"text":"search_query: bike lane"}
//     {"embedding":[0.01, ...]}   or   {"error":"..."}
//
// It answers requests until stdin closes. Its log goes to stderr. The model's prefix is part of the
// text it is sent, and the vector is normalized to length 1, as Ollama's is.

#include "ggml.h"
#include "llama.h"

#include <nlohmann/json.hpp>

#include <algorithm>
#include <clocale>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <iostream>
#include <memory>
#include <stdexcept>
#include <string>
#include <vector>

#if defined(_WIN32)
#    define WIN32_LEAN_AND_MEAN
#    ifndef NOMINMAX
#        define NOMINMAX
#    endif
#    include <windows.h>
// after windows.h
#    include <fcntl.h>
#    include <io.h>
#    include <shellapi.h>
#endif

using json = nlohmann::ordered_json;

namespace {

struct Options {
    std::string model;
    int         threads = 1; // the website host allows 25 processes and threads for the whole account
};

constexpr const char * usage =
    "usage: ucr-embed --model FILE [--threads N]\n"
    "Reads {\"text\":\"...\"} lines on stdin and writes {\"embedding\":[...]} lines on stdout.\n";

// The arguments as UTF-8. On Windows main() gets them in the ANSI code page, which loses a user
// name that it cannot represent, and the model is in the user's folder.
std::vector<std::string> arguments(int argc, char ** argv) {
    std::vector<std::string> args;
#if defined(_WIN32)
    (void) argc;
    (void) argv;
    int        n    = 0;
    wchar_t ** wide = CommandLineToArgvW(GetCommandLineW(), &n);
    for (int i = 1; wide != nullptr && i < n; ++i) {
        const int   size = WideCharToMultiByte(CP_UTF8, 0, wide[i], -1, nullptr, 0, nullptr, nullptr);
        std::string arg(size > 0 ? size - 1 : 0, '\0');
        if (size > 1) {
            WideCharToMultiByte(CP_UTF8, 0, wide[i], -1, &arg[0], size, nullptr, nullptr);
        }
        args.push_back(arg);
    }
    LocalFree(wide);
#else
    args.assign(argv + 1, argv + argc);
#endif
    return args;
}

bool parse(const std::vector<std::string> & args, Options & options) {
    for (size_t i = 0; i < args.size(); ++i) {
        const bool has_value = i + 1 < args.size();
        if (args[i] == "--model" && has_value) {
            options.model = args[++i];
        } else if (args[i] == "--threads" && has_value) {
            options.threads = std::atoi(args[++i].c_str());
        } else {
            return false;
        }
    }
    return !options.model.empty() && options.threads >= 1 && options.threads <= 64;
}

// The x86-64 build uses these instructions without checking for them, so an older processor would
// stop with an illegal instruction and no message. main.cpp itself is built without them.
bool cpu_supported() {
#if defined(__x86_64__) && (defined(__GNUC__) || defined(__clang__))
    __builtin_cpu_init();
    return __builtin_cpu_supports("avx2") && __builtin_cpu_supports("fma") && __builtin_cpu_supports("bmi2");
#elif defined(_M_X64)
    return IsProcessorFeaturePresent(40 /* PF_AVX2_INSTRUCTIONS_AVAILABLE */) != 0;
#else
    return true;
#endif
}

void log_to_stderr(ggml_log_level level, const char * text, void *) {
    static bool show = false; // a continued line follows the line before it
    if (level != GGML_LOG_LEVEL_CONT) {
        show = level == GGML_LOG_LEVEL_ERROR;
    }
    if (show) {
        std::fputs(text, stderr);
    }
}

struct Free {
    void operator()(llama_model * p) const { llama_model_free(p); }
    void operator()(llama_context * p) const { llama_free(p); }
    void operator()(llama_batch_ext * p) const { llama_batch_ext_free(p); }
};

class Embedder {
  public:
    explicit Embedder(const Options & options) : threads(options.threads) {
        llama_model_params params = llama_model_default_params();
        params.n_gpu_layers       = 0;
        params.load_mode          = LLAMA_LOAD_MODE_MMAP; // shared with other helpers through the page cache
        params.use_extra_bufts    = false; // no repacked second copy of the weights, for one question
        model.reset(llama_model_load_from_file(options.model.c_str(), params));
        if (!model) {
            throw std::runtime_error("cannot load the model " + options.model);
        }
    }

    std::vector<float> embed(const std::string & text) {
        const std::vector<llama_token> tokens = tokenize(text);
        reserve(tokens.size());
        llama_memory_clear(llama_get_memory(context.get()), true);

        std::unique_ptr<llama_batch_ext, Free> batch(llama_batch_ext_init(context.get()));
        for (size_t i = 0; i < tokens.size(); ++i) {
            const int32_t index = llama_batch_ext_add_token(batch.get(), 0, tokens[i]);
            const auto    pos   = static_cast<llama_pos>(i);
            if (index < 0 || !llama_batch_ext_set_pos(batch.get(), index, &pos) ||
                !llama_batch_ext_set_output_embd(batch.get(), index, true)) {
                throw std::runtime_error("cannot build the batch");
            }
        }
        if (llama_process(context.get(), LLAMA_PROCESS_TYPE_DECODE, batch.get()) != 0) {
            throw std::runtime_error("the model failed on this text");
        }
        const float * pooled = llama_get_embeddings_seq(context.get(), 0);
        if (pooled == nullptr) {
            throw std::runtime_error("the model gave no embedding");
        }
        return normalized(pooled, llama_model_n_embd_out(model.get()));
    }

  private:
    // The text's tokens with the model's start and end tokens. A text longer than the model reads is
    // cut, and keeps its end token.
    std::vector<llama_token> tokenize(const std::string & text) const {
        const llama_vocab *      vocab = llama_model_get_vocab(model.get());
        std::vector<llama_token> tokens(text.size() + 8); // never more tokens than bytes, plus the special ones
        const int32_t            n = llama_tokenize(vocab, text.data(), static_cast<int32_t>(text.size()), tokens.data(),
                                                    static_cast<int32_t>(tokens.size()), true, false);
        if (n <= 0) {
            throw std::runtime_error("cannot read the text");
        }
        tokens.resize(n);
        const auto limit = static_cast<size_t>(llama_model_n_ctx_train(model.get()));
        if (tokens.size() > limit) {
            tokens[limit - 1] = tokens.back();
            tokens.resize(limit);
        }
        return tokens;
    }

    // Makes a context that holds n tokens. Its buffers grow with its size, so it is made for the text
    // and not for the longest one the model reads.
    void reserve(size_t n) {
        if (context && n <= capacity) {
            return;
        }
        capacity                    = std::max<size_t>(256, (n + 63) / 64 * 64);
        llama_context_params params = llama_context_default_params();
        params.n_ctx = params.n_batch = params.n_ubatch = static_cast<uint32_t>(capacity);
        params.n_seq_max                                = 1;
        params.n_threads = params.n_threads_batch = threads;
        params.embeddings                         = true;
        params.pooling_type                       = LLAMA_POOLING_TYPE_MEAN;
        params.no_perf                            = true;
        context.reset(); // free the old buffers first
        context.reset(llama_init_from_model(model.get(), params));
        if (!context) {
            throw std::runtime_error("not enough memory for the model");
        }
    }

    static std::vector<float> normalized(const float * v, int32_t n) {
        double sum = 0;
        for (int32_t i = 0; i < n; ++i) {
            sum += static_cast<double>(v[i]) * v[i];
        }
        if (!(sum > 0) || !std::isfinite(sum)) {
            throw std::runtime_error("the embedding is not usable");
        }
        const double       length = std::sqrt(sum);
        std::vector<float> out(n);
        for (int32_t i = 0; i < n; ++i) {
            out[i] = static_cast<float>(v[i] / length);
        }
        return out;
    }

    int                                  threads;
    size_t                               capacity = 0;
    std::unique_ptr<llama_model, Free>   model;
    std::unique_ptr<llama_context, Free> context; // after model: it is freed first
};

void reply(const json & value) {
    // A message can hold bytes that are not UTF-8, such as a path. Replace them: dump() throws.
    std::cout << value.dump(-1, ' ', false, json::error_handler_t::replace) << '\n' << std::flush;
}

void reply_error(const std::string & message) {
    reply(json{ { "error", message } });
}

std::string request_text(const std::string & line) {
    const json request = json::parse(line, nullptr, false);
    if (!request.is_object() || !request.contains("text") || !request["text"].is_string()) {
        throw std::runtime_error("a request is a JSON object with a \"text\" string");
    }
    const auto text = request["text"].get<std::string>();
    if (text.empty()) {
        throw std::runtime_error("the text is empty");
    }
    return text;
}

} // namespace

int main(int argc, char ** argv) {
    std::setlocale(LC_NUMERIC, "C");
#if defined(_WIN32)
    _setmode(_fileno(stdin), _O_BINARY);
    _setmode(_fileno(stdout), _O_BINARY);
#endif
    Options options;
    if (!parse(arguments(argc, argv), options)) {
        std::fputs(usage, stderr);
        return 2;
    }
    if (!cpu_supported()) {
        reply_error("this processor has no AVX2, which ucr-embed needs");
        return 1;
    }
    llama_log_set(log_to_stderr, nullptr);
    llama_backend_init();
    try {
        Embedder    embedder(options);
        std::string line;
        while (std::getline(std::cin, line)) {
            try {
                reply(json{ { "embedding", embedder.embed(request_text(line)) } });
            } catch (const std::exception & e) {
                reply_error(e.what());
            }
        }
    } catch (const std::exception & e) {
        reply_error(e.what());
        return 1;
    }
    return 0;
}
