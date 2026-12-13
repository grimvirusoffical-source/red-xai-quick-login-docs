vcpkg_from_github(
    OUT_SOURCE_PATH SOURCE_PATH
    REPO grimvirusoffical-source/Red-SecretsXAI
    REF v0.3.1
    SHA512 0
    HEAD_REF main
)

# Port builds packages/cpp against core/ in the same repo checkout
vcpkg_cmake_configure(
    SOURCE_PATH "${SOURCE_PATH}/packages/cpp"
    OPTIONS
        -DRSX_ROOT=${SOURCE_PATH}/core
        -DREDXAI_INSTALL=ON
)
vcpkg_cmake_install()
vcpkg_cmake_config_fix(PACKAGE_NAME red-xai-encrypt)
file(INSTALL "${SOURCE_PATH}/LICENSE" DESTINATION "${CURRENT_PACKAGES_DIR}/share/${PORT}" RENAME copyright)
