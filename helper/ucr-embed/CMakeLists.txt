# Builds ucr-embed against a checkout of llama.cpp. Use build.sh, which fetches the pinned commit.
cmake_minimum_required(VERSION 3.18)
project(ucr-embed CXX C)

set(LLAMA_CPP_DIR "" CACHE PATH "llama.cpp source folder")
if(NOT EXISTS "${LLAMA_CPP_DIR}/include/llama.h")
  message(FATAL_ERROR "LLAMA_CPP_DIR is not a llama.cpp source folder: '${LLAMA_CPP_DIR}'")
endif()

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
if(NOT CMAKE_BUILD_TYPE AND NOT CMAKE_CONFIGURATION_TYPES)
  set(CMAKE_BUILD_TYPE Release)
endif()

# One file with nothing to install beside it.
set(BUILD_SHARED_LIBS OFF CACHE BOOL "" FORCE)
set(CMAKE_MSVC_RUNTIME_LIBRARY "MultiThreaded")
if(CMAKE_SYSTEM_NAME STREQUAL "Linux" OR MINGW)
  set(CMAKE_EXE_LINKER_FLAGS "${CMAKE_EXE_LINKER_FLAGS} -static")
endif()

# The processor of the machine that builds is not the one that runs it. On x86-64 the build needs
# AVX2 (2013 and later); main.cpp checks for it and says so.
set(GGML_NATIVE OFF CACHE BOOL "" FORCE)
if(CMAKE_SYSTEM_PROCESSOR MATCHES "^(x86_64|AMD64|amd64)$")
  foreach(feature SSE42 AVX AVX2 BMI2 FMA F16C)
    set(GGML_${feature} ON CACHE BOOL "" FORCE)
  endforeach()
endif()
# Threads only as asked, and no GPU or BLAS library: they are not on every machine.
foreach(feature OPENMP METAL BLAS ACCELERATE)
  set(GGML_${feature} OFF CACHE BOOL "" FORCE)
endforeach()

# Only the library: none of llama.cpp's programs, its server or its downloader.
foreach(part COMMON TESTS TOOLS EXAMPLES SERVER APP)
  set(LLAMA_BUILD_${part} OFF CACHE BOOL "" FORCE)
endforeach()
set(LLAMA_OPENSSL OFF CACHE BOOL "" FORCE)
add_subdirectory("${LLAMA_CPP_DIR}" llama.cpp EXCLUDE_FROM_ALL)

add_executable(ucr-embed main.cpp)
target_link_libraries(ucr-embed PRIVATE llama)
target_include_directories(ucr-embed PRIVATE "${LLAMA_CPP_DIR}/vendor")
if(MSVC)
  target_compile_options(ucr-embed PRIVATE /W4 /utf-8)
else()
  target_compile_options(ucr-embed PRIVATE -Wall -Wextra)
endif()
set_target_properties(ucr-embed PROPERTIES RUNTIME_OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}/bin")
