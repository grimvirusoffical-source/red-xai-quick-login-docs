cmake_minimum_required(VERSION 3.16)
project(red-xai-encrypt VERSION 0.3.1 LANGUAGES CXX)
set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)

option(REDXAI_BUILD_SHARED "Build shared librsx" ON)
option(REDXAI_INSTALL "Install headers and libs" ON)

set(RSX_ROOT "${CMAKE_CURRENT_SOURCE_DIR}/../../core" CACHE PATH "Path to librsx core")
if(NOT EXISTS "${RSX_ROOT}/src/abi.cpp")
  set(RSX_ROOT "${CMAKE_CURRENT_SOURCE_DIR}/core")
endif()

set(RSX_SOURCES
  ${RSX_ROOT}/src/util/wipe.cpp
  ${RSX_ROOT}/src/util/atomic_out.cpp
  ${RSX_ROOT}/src/util/hw_token.cpp
  ${RSX_ROOT}/src/util/hw_linux_tpm.cpp
  ${RSX_ROOT}/src/util/hw_macos.cpp
  ${RSX_ROOT}/src/util/hw_windows.cpp
  ${RSX_ROOT}/src/hash/sha256.cpp
  ${RSX_ROOT}/src/hash/blake2b.cpp
  ${RSX_ROOT}/src/mac/hmac.cpp
  ${RSX_ROOT}/src/cipher/chacha20.cpp
  ${RSX_ROOT}/src/cipher/chacha20_simd.cpp
  ${RSX_ROOT}/src/cipher/feistel.cpp
  ${RSX_ROOT}/src/kdf/argon2id.cpp
  ${RSX_ROOT}/src/kdf/shamir.cpp
  ${RSX_ROOT}/src/format/stream.cpp
  ${RSX_ROOT}/src/format/legacy.cpp
  ${RSX_ROOT}/src/format/container.cpp
  ${RSX_ROOT}/src/archive/lz.cpp
  ${RSX_ROOT}/src/archive/archive.cpp
  ${RSX_ROOT}/src/archive/sanitize.cpp
  ${RSX_ROOT}/src/format/duress.cpp
  ${RSX_ROOT}/src/archive/preview.cpp
  ${RSX_ROOT}/src/session/session.cpp
  ${RSX_ROOT}/src/session/ratchet.cpp
  ${RSX_ROOT}/src/abi.cpp
)

add_library(rsx SHARED ${RSX_SOURCES})
set_target_properties(rsx PROPERTIES INSTALL_RPATH "$ORIGIN")
target_include_directories(rsx
  PUBLIC
    $<BUILD_INTERFACE:${CMAKE_CURRENT_SOURCE_DIR}/include/redxai>
    $<BUILD_INTERFACE:${RSX_ROOT}/include>
    $<INSTALL_INTERFACE:include/redxai>
  PRIVATE
    ${RSX_ROOT}/src
)
target_compile_options(rsx PRIVATE -Wall -Wextra -fPIC -O2)
find_package(Threads REQUIRED)
target_link_libraries(rsx PUBLIC Threads::Threads)
set_target_properties(rsx PROPERTIES OUTPUT_NAME rsx
  VERSION ${PROJECT_VERSION} SOVERSION 0)

# Header-only easy API interface target
add_library(red-xai-encrypt INTERFACE)
add_library(RedXAI::Encrypt ALIAS red-xai-encrypt)
target_link_libraries(red-xai-encrypt INTERFACE rsx)
target_include_directories(red-xai-encrypt INTERFACE
  $<BUILD_INTERFACE:${CMAKE_CURRENT_SOURCE_DIR}/include>
  $<INSTALL_INTERFACE:include>
)

include(GNUInstallDirs)
if(REDXAI_INSTALL)
  install(TARGETS rsx red-xai-encrypt
    EXPORT red-xai-encrypt-targets
    ARCHIVE DESTINATION ${CMAKE_INSTALL_LIBDIR}
    LIBRARY DESTINATION ${CMAKE_INSTALL_LIBDIR}
    RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR}
  )
  install(DIRECTORY include/redxai DESTINATION ${CMAKE_INSTALL_INCLUDEDIR})
  install(EXPORT red-xai-encrypt-targets
    FILE red-xai-encrypt-targets.cmake
    NAMESPACE RedXAI::
    DESTINATION ${CMAKE_INSTALL_LIBDIR}/cmake/red-xai-encrypt
  )
  include(CMakePackageConfigHelpers)
  write_basic_package_version_file(
    "${CMAKE_CURRENT_BINARY_DIR}/red-xai-encrypt-config-version.cmake"
    VERSION ${PROJECT_VERSION}
    COMPATIBILITY SameMajorVersion
  )
  file(WRITE "${CMAKE_CURRENT_BINARY_DIR}/red-xai-encrypt-config.cmake"
"include(\"\${CMAKE_CURRENT_LIST_DIR}/red-xai-encrypt-targets.cmake\")\n")
  install(FILES
    "${CMAKE_CURRENT_BINARY_DIR}/red-xai-encrypt-config.cmake"
    "${CMAKE_CURRENT_BINARY_DIR}/red-xai-encrypt-config-version.cmake"
    DESTINATION ${CMAKE_INSTALL_LIBDIR}/cmake/red-xai-encrypt
  )
endif()
