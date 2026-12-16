qt_add_executable(test_bridge_smoke
    test_bridge_smoke.cpp
)

target_compile_options(test_bridge_smoke PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_bridge_smoke PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_bridge_smoke PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME bridge_smoke COMMAND test_bridge_smoke)

qt_add_executable(test_json_list_model
    test_json_list_model.cpp
)

target_compile_options(test_json_list_model PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_json_list_model PRIVATE
    peerpolis_music_ui
    Qt6::Test
)

set_target_properties(test_json_list_model PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME json_list_model COMMAND test_json_list_model)

qt_add_executable(test_audio_controller
    test_audio_controller.cpp
    test_audio_backend.h
)

target_compile_options(test_audio_controller PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_audio_controller PRIVATE
    peerpolis_music_ui
    Qt6::Test
)

set_target_properties(test_audio_controller PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME audio_controller COMMAND test_audio_controller)


qt_add_executable(test_m11_ui
    test_m11_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m11_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m11_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m11_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m11_ui COMMAND test_m11_ui)

# UI Milestone 79: scrobbling authorization (browser flow + keyring + states).
qt_add_executable(test_m79_ui
    test_m79_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m79_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m79_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m79_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m79_ui COMMAND test_m79_ui)

# UI Milestone 80: hashtag navigation (chips, tag page, states, back stack).
qt_add_executable(test_m80_ui
    test_m80_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m80_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m80_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m80_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m80_ui COMMAND test_m80_ui)

# UI Milestone 19: Debrid diagnostics.
qt_add_executable(test_m19_ui
    test_m19_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m19_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m19_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m19_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m19_ui COMMAND test_m19_ui)

if(PEERPOLIS_HAS_DBUS)
    qt_add_executable(test_mpris_controller
        test_mpris_controller.cpp
        fake_cast_backend.h
    )

    target_compile_options(test_mpris_controller PRIVATE
        -Wall
        -Wextra
    )

    target_link_libraries(test_mpris_controller PRIVATE
        peerpolis_music_ui
        Qt6::Test
    )

    set_target_properties(test_mpris_controller PROPERTIES
        BUILD_RPATH "${MUSICCORE_LIB_DIR}"
    )

    add_test(NAME mpris_controller COMMAND test_mpris_controller)
endif()

qt_add_executable(test_m12_ui
    test_m12_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m12_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m12_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m12_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m12_ui COMMAND test_m12_ui)

qt_add_executable(test_m13_ui
    test_m13_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m13_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m13_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m13_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m13_ui COMMAND test_m13_ui)

qt_add_executable(test_m14_ui
    test_m14_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m14_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m14_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m14_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m14_ui COMMAND test_m14_ui)

qt_add_executable(test_m15_ui
    test_m15_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m15_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m15_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m15_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m15_ui COMMAND test_m15_ui)

qt_add_executable(test_m15_navigation
    test_m15_navigation.cpp
    stub_core_bridge.h
)

target_compile_options(test_m15_navigation PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m15_navigation PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m15_navigation PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m15_navigation COMMAND test_m15_navigation)

qt_add_executable(test_m16_shortcuts
    test_m16_shortcuts.cpp
    test_keyboard_harness.h
    stub_core_bridge.h
)

target_compile_options(test_m16_shortcuts PRIVATE
    -Wall
    -Wextra
)

target_compile_definitions(test_m16_shortcuts PRIVATE
    PEERPOLIS_QML_DIR="${CMAKE_SOURCE_DIR}/ui/qml"
)

target_link_libraries(test_m16_shortcuts PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m16_shortcuts PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m16_shortcuts COMMAND test_m16_shortcuts)

qt_add_executable(test_m16_focus
    test_m16_focus.cpp
    test_keyboard_harness.h
    stub_core_bridge.h
)

target_compile_options(test_m16_focus PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m16_focus PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m16_focus PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m16_focus COMMAND test_m16_focus)

qt_add_executable(test_m18_ui
    test_m18_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
    test_audio_backend.h
)

target_compile_options(test_m18_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m18_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m18_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m18_ui COMMAND test_m18_ui)

qt_add_executable(test_m17_ui
    test_m17_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m17_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m17_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m17_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m17_ui COMMAND test_m17_ui)

add_test(
    NAME cli_version
    COMMAND "${CMAKE_COMMAND}"
        "-DPEERPOLIS_BIN=$<TARGET_FILE:peerpolis-music>"
        "-DEXPECTED_VERSION=${PEERPOLIS_APP_VERSION}"
        -P "${CMAKE_CURRENT_SOURCE_DIR}/check_cli_version.cmake"
)

# UI Milestone 20: album source chooser and downloads manager.
qt_add_executable(test_m20_ui
    test_m20_ui.cpp
    test_keyboard_harness.h
    stub_core_bridge.h
)

target_compile_options(test_m20_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m20_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m20_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m20_ui COMMAND test_m20_ui)

# UI Milestone 21: buffered timeline layers, overlay text and no-layout-shift contract.
qt_add_executable(test_m21_ui
    test_m21_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m21_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m21_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m21_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m21_ui COMMAND test_m21_ui)

# UI Milestone 22: album source & download feedback hardening.
qt_add_executable(test_offline_scope_store
    test_offline_scope_store.cpp
)

target_compile_options(test_offline_scope_store PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_offline_scope_store PRIVATE
    peerpolis_music_ui
    Qt6::Test
)

set_target_properties(test_offline_scope_store PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME offline_scope_store COMMAND test_offline_scope_store)

qt_add_executable(test_m22_ui
    test_m22_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m22_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m22_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m22_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m22_ui COMMAND test_m22_ui)

qt_add_executable(test_m22_dialog_ui
    test_m22_dialog_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m22_dialog_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m22_dialog_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m22_dialog_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m22_dialog_ui COMMAND test_m22_dialog_ui)

qt_add_executable(test_m35_ui
    test_m35_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m35_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m35_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m35_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m35_ui COMMAND test_m35_ui)

qt_add_executable(test_m60_ui
    test_m60_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m60_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m60_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m60_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m60_ui COMMAND test_m60_ui)

qt_add_executable(test_m63_ui
    test_m63_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m63_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m63_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m63_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m63_ui COMMAND test_m63_ui)

qt_add_executable(test_m22_cache_ui
    test_m22_cache_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m22_cache_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m22_cache_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m22_cache_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m22_cache_ui COMMAND test_m22_cache_ui)

# UI Milestone 23: symbol/short search, Follow state, Music Taste rename.
qt_add_executable(test_m23_ui
    test_m23_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m23_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m23_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m23_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m23_ui COMMAND test_m23_ui)

# UI Milestone 24: comprehensive hints and accessibility inventory.
qt_add_executable(test_m24_ui
    test_m24_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m24_ui PRIVATE
    -Wall
    -Wextra
)

target_compile_definitions(test_m24_ui PRIVATE
    M24_SOURCE_DIR="${CMAKE_SOURCE_DIR}/ui/qml"
)

target_link_libraries(test_m24_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m24_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m24_ui COMMAND test_m24_ui)

# UI Milestone 24.1: derived hint coverage and state-hint contract.
qt_add_executable(test_m24_1_ui
    test_m24_1_ui.cpp
    hint_inventory.h
    stub_core_bridge.h
)

target_compile_options(test_m24_1_ui PRIVATE
    -Wall
    -Wextra
)

target_compile_definitions(test_m24_1_ui PRIVATE
    M24_SOURCE_DIR="${CMAKE_SOURCE_DIR}/ui/qml"
)

target_link_libraries(test_m24_1_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m24_1_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m24_1_ui COMMAND test_m24_1_ui)

# UI Milestone 25: rich network diagnostics (Phase 1, Core M16 port mapping).
qt_add_executable(test_m25_ui
    test_m25_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m25_ui PRIVATE
    -Wall
    -Wextra
)

target_compile_definitions(test_m25_ui PRIVATE
    M25_FIXTURE_PATH="${CMAKE_SOURCE_DIR}/ui/tests/fixtures/m25_diagnostics.json"
)

target_link_libraries(test_m25_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m25_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m25_ui COMMAND test_m25_ui)

# UI Milestone 25.1: port reachability self-test (Core M16.1).
qt_add_executable(test_m25_1_ui
    test_m25_1_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m25_1_ui PRIVATE
    -Wall
    -Wextra
)

target_compile_definitions(test_m25_1_ui PRIVATE
    M25_1_FIXTURE_PATH="${CMAKE_SOURCE_DIR}/ui/tests/fixtures/m25_1_reachability.json"
)

target_link_libraries(test_m25_1_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m25_1_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m25_1_ui COMMAND test_m25_1_ui)

qt_add_executable(test_m26_ui
    test_m26_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m26_ui PRIVATE
    -Wall
    -Wextra
)

target_compile_definitions(test_m26_ui PRIVATE
    M26_SOURCE_DIR="${CMAKE_SOURCE_DIR}/ui/qml"
)

target_link_libraries(test_m26_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m26_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m26_ui COMMAND test_m26_ui)

# UI Milestone 27: unified library pin kinds, canonical paths, migration banner.
qt_add_executable(test_m27_ui
    test_m27_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m27_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m27_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m27_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m27_ui COMMAND test_m27_ui)

# UI Milestone 27.1: AlbumView missing-state wiring and legacy folder retirement.
qt_add_executable(test_m27_1_ui
    test_m27_1_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m27_1_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m27_1_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m27_1_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m27_1_ui COMMAND test_m27_1_ui)

# UI Milestone 22b: Choose Source dialog repair (overlay sizing, no-blank
# states, pinned/downloading reference views, Ask opt-in, Go golden fixtures).
qt_add_executable(test_m22b_ui
    test_m22b_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m22b_ui PRIVATE
    -Wall
    -Wextra
)

target_compile_definitions(test_m22b_ui PRIVATE
    M22B_FIXTURE_DIR="${CMAKE_SOURCE_DIR}/ui/tests/fixtures/m22b"
)

target_link_libraries(test_m22b_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m22b_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m22b_ui COMMAND test_m22b_ui)

# UI Milestone 22c: Choose Source dialog polish (checkbox overlap, close glyph,
# centered spinner, visible Debrid instant-cache info).
qt_add_executable(test_m22c_ui
    test_m22c_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m22c_ui PRIVATE
    -Wall
    -Wextra
)

target_compile_definitions(test_m22c_ui PRIVATE
    M22B_FIXTURE_DIR="${CMAKE_SOURCE_DIR}/ui/tests/fixtures/m22b"
)

target_link_libraries(test_m22c_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m22c_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m22c_ui COMMAND test_m22c_ui)

# UI Milestone 22d: shared OverlayPanel geometry/modality/focus regressions.
qt_add_executable(test_m22d_ui
    test_m22d_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_definitions(test_m22d_ui PRIVATE
    M22B_FIXTURE_DIR="${CMAKE_SOURCE_DIR}/ui/tests/fixtures/m22b"
)

target_compile_options(test_m22d_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m22d_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m22d_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m22d_ui COMMAND test_m22d_ui)

add_test(NAME m22d_ui_scale15 COMMAND test_m22d_ui)
set_tests_properties(m22d_ui_scale15 PROPERTIES ENVIRONMENT "QT_SCALE_FACTOR=1.5")

# UI Milestone 29: input modality, window-root focus and pointer/touch ring suppression.
qt_add_executable(test_m29_focus_ui
    test_m29_focus_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m29_focus_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m29_focus_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m29_focus_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m29_focus_ui COMMAND test_m29_focus_ui)

# UI Milestone 29: truthful local-availability badge and live projection.
qt_add_executable(test_m29_availability_ui
    test_m29_availability_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m29_availability_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m29_availability_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m29_availability_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m29_availability_ui COMMAND test_m29_availability_ui)

# UI Milestone 30: client-local recent searches (empty-query state machine, commit
# point and zero non-local command assertions).
qt_add_executable(test_m30_ui
    test_m30_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m30_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m30_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m30_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m30_ui COMMAND test_m30_ui)

# UI Milestone 32: Debrid warm consent (default off, per-provider allow-list) and
# the per-download "Cache on Debrid" action (mapping-id-only payload).
qt_add_executable(test_m32_ui
    test_m32_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m32_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m32_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m32_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m32_ui COMMAND test_m32_ui)

# UI Milestone 33: Debrid-aware album sources (post-render state, merge, watchdog,
# and the explicit cache-then-download confirmation).
qt_add_executable(test_m33_ui
    test_m33_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m33_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m33_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m33_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m33_ui COMMAND test_m33_ui)

# UI Milestone 34: Source ordering configuration, summary banners, and
# post-render Debrid re-ranking.
qt_add_executable(test_m34_ui
    test_m34_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m34_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m34_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m34_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m34_ui COMMAND test_m34_ui)

# UI Milestone 31: Library "All" tab, section containers, and Liked Songs row rendering.
qt_add_executable(test_m31_ui
    test_m31_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m31_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m31_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m31_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m31_ui COMMAND test_m31_ui)

# UI Milestone 36: Downloads Active/Completed truthfulness, Debrid track lists,
# and non-destructive Debrid cache removal.
qt_add_executable(test_m36_ui
    test_m36_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m36_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m36_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m36_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m36_ui COMMAND test_m36_ui)

# UI Milestone 37: Library auto-promotion policy editing and promotion/dedupe
# counters in Settings.
qt_add_executable(test_m37_ui
    test_m37_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m37_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m37_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m37_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m37_ui COMMAND test_m37_ui)

# UI Milestone 27.2: Remote-Daemon Library Mirror UI, provenance, and maintenance.
qt_add_executable(test_m27_2_ui
    test_m27_2_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m27_2_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m27_2_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m27_2_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m27_2_ui COMMAND test_m27_2_ui)

# UI Milestone 38: YouTube Music configurable content source, weak-torrent threshold
# and override, Addons capability card, AlbumSources merge, and Downloads parity.
qt_add_executable(test_m38_ui
    test_m38_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m38_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m38_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m38_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m38_ui COMMAND test_m38_ui)

# UI Milestone 49: Home "Recently Played" album-level shelf, navigation, and context menu.
qt_add_executable(test_m49_ui
    test_m49_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m49_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m49_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m49_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m49_ui COMMAND test_m49_ui)

# UI Milestone 54: Discography badge and dual-scope selector in Choose Source.
qt_add_executable(test_m54_ui
    test_m54_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m54_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m54_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m54_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m54_ui COMMAND test_m54_ui)

# UI Milestone 55: Discographies tab in TransfersView & Track Source Cache management in SettingsView.
qt_add_executable(test_m55_ui
    test_m55_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m55_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m55_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m55_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m55_ui COMMAND test_m55_ui)

qt_add_executable(test_m56_ui
    test_m56_ui.cpp
    stub_core_bridge.h
    test_audio_backend.h
    test_keyboard_harness.h
)

target_compile_options(test_m56_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m56_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m56_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m56_ui COMMAND test_m56_ui)

# UI Milestone 57: playlist import preview, commit, unmatched copy and errors.
qt_add_executable(test_m57_ui
    test_m57_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m57_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m57_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m57_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m57_ui COMMAND test_m57_ui)

# UI Milestone 67: library curation (tag preview/commit, duplicate review/merge).
qt_add_executable(test_m67_ui
    test_m67_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m67_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m67_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m67_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m67_ui COMMAND test_m67_ui)

# UI Milestone 58: album-scoped Debrid cache selection (candidate ids vs explicit
# full-discography intent).
qt_add_executable(test_m58_ui
    test_m58_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m58_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m58_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m58_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m58_ui COMMAND test_m58_ui)

# UI Milestone 59.1: YouTube Music public playlist import.
qt_add_executable(test_m59_1_ui
    test_m59_1_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m59_1_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m59_1_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m59_1_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m59_1_ui COMMAND test_m59_1_ui)

# UI Milestone 69: migration & interop wizard.
qt_add_executable(test_m69_ui
    test_m69_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m69_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m69_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m69_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m69_ui COMMAND test_m69_ui)

# UI Milestone 61: Transfers surface (downloads + uploads) and Core M32 peer detail.
qt_add_executable(test_m61_ui
    test_m61_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m61_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m61_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m61_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m61_ui COMMAND test_m61_ui)
# UI Milestone 62.1: offscreen regression for the Active classifier.
qt_add_executable(test_m62_ui
    test_m62_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m62_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m62_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m62_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m62_ui COMMAND test_m62_ui)

# UI Milestone 75: offline inventory and local file inspector.
qt_add_executable(test_m75_ui
    test_m75_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m75_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m75_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m75_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m75_ui COMMAND test_m75_ui)

# UI Milestone 64: playback comforts (sleep timer, speed, silence skip).
qt_add_executable(test_m64_ui
    test_m64_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m64_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m64_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m64_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m64_ui COMMAND test_m64_ui)

# UI Milestone 65: smart playlists, playlist folders and personal queue editing.
qt_add_executable(test_m65_ui
    test_m65_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m65_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m65_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m65_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m65_ui COMMAND test_m65_ui)

# UI Milestone 61.2: retirement of the Transfers compatibility aliases.
qt_add_executable(test_m61_2_ui
    test_m61_2_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m61_2_ui PRIVATE
    -Wall
    -Wextra
)

target_compile_definitions(test_m61_2_ui PRIVATE
    M24_SOURCE_DIR="${CMAKE_SOURCE_DIR}/ui/qml"
)

target_link_libraries(test_m61_2_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m61_2_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m61_2_ui COMMAND test_m61_2_ui)

# UI Milestone 61.1: upload row catalog identity and Open album.
qt_add_executable(test_m61_1_ui
    test_m61_1_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m61_1_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m61_1_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m61_1_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m61_1_ui COMMAND test_m61_1_ui)

# UI Milestone 86: upload row Core M40 display metadata is display-only.
qt_add_executable(test_m86_ui
    test_m86_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m86_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m86_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m86_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m86_ui COMMAND test_m86_ui)

# UI Milestone 87: Material Symbols icon font readiness, codepoint map
# lockstep, sleep/speed icon buttons and the icon-source sweep gates.
qt_add_executable(test_m87_ui
    test_m87_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m87_ui PRIVATE
    -Wall
    -Wextra
)

target_compile_definitions(test_m87_ui PRIVATE
    M87_SOURCE_DIR="${CMAKE_SOURCE_DIR}/ui/qml"
)

target_link_libraries(test_m87_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m87_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m87_ui COMMAND test_m87_ui)

# UI Milestone 93: editable sleep/speed preset rows, end-of-album timer,
# wheel and middle-click gestures on PlayerBar and NowPlayingSheet.
qt_add_executable(test_m93_ui
    test_m93_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m93_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m93_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m93_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m93_ui COMMAND test_m93_ui)

# UI Milestone 94: Auto-Radio badge/stop tooltip, QueuePanel radio header &
# mode switcher, and Main radio.start metadata/toast handling.
qt_add_executable(test_m94_ui
    test_m94_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
    fake_desktop_integration.h
)

target_compile_options(test_m94_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m94_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m94_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m94_ui COMMAND test_m94_ui)

# UI Milestone 66.1: both transports in the picker, Chromecast selection order.
qt_add_executable(test_m66_1_ui
    test_m66_1_ui.cpp
    stub_core_bridge.h
    fake_cast_backend.h
    test_audio_backend.h
)

target_compile_options(test_m66_1_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m66_1_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m66_1_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m66_1_ui COMMAND test_m66_1_ui)

# UI Milestone 66: cast picker states, handoff ordering and local fallback.
qt_add_executable(test_m66_ui
    test_m66_ui.cpp
    stub_core_bridge.h
    fake_cast_backend.h
)

target_compile_options(test_m66_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m66_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m66_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m66_ui COMMAND test_m66_ui)

# UI Milestone 71: cross-device continuity sheet, prompt, confirmation and chip.
qt_add_executable(test_m71_ui
    test_m71_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m71_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m71_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m71_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m71_ui COMMAND test_m71_ui)

# UI Milestone 70: remote consent dialog and the controlled-by player chip.
qt_add_executable(test_m70_ui
    test_m70_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m70_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m70_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m70_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m70_ui COMMAND test_m70_ui)

# UI Milestone 68: tray actions, update-check presentation and single instance.
qt_add_executable(test_m68_desktop
    test_m68_desktop.cpp
    test_audio_backend.h
    fake_cast_backend.h
)

target_compile_options(test_m68_desktop PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m68_desktop PRIVATE
    peerpolis_music_ui
    Qt6::Test
)

set_target_properties(test_m68_desktop PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m68_desktop COMMAND test_m68_desktop)

# UI Milestone 68: actionable-only notifications.
qt_add_executable(test_m68_notifications
    test_m68_notifications.cpp
)

target_compile_options(test_m68_notifications PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m68_notifications PRIVATE
    peerpolis_music_ui
    Qt6::Test
)

set_target_properties(test_m68_notifications PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m68_notifications COMMAND test_m68_notifications)

# UI Milestone 68: opt-in local crash reports.
qt_add_executable(test_m68_crash
    test_m68_crash.cpp
)

target_compile_options(test_m68_crash PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m68_crash PRIVATE
    peerpolis_music_ui
    Qt6::Test
)

set_target_properties(test_m68_crash PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m68_crash COMMAND test_m68_crash)

# UI Milestone 68: offscreen QML suite for the mini player, settings, update
# card, diagnostics bundle and crash/quit dialogs.
qt_add_executable(test_m68_ui
    test_m68_ui.cpp
    stub_core_bridge.h
    fake_desktop_integration.h
)

target_compile_options(test_m68_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m68_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m68_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m68_ui COMMAND test_m68_ui)

qt_add_executable(test_m72_ui
    test_m72_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m72_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m72_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m72_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m72_ui COMMAND test_m72_ui)

qt_add_executable(test_m73_ui
    test_m73_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m73_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m73_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m73_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m73_ui COMMAND test_m73_ui)

qt_add_executable(test_m74_ui
    test_m74_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m74_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m74_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m74_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m74_ui COMMAND test_m74_ui)

qt_add_executable(test_m76_ui
    test_m76_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m76_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m76_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m76_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m76_ui COMMAND test_m76_ui)

qt_add_executable(test_m77_ui
    test_m77_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m77_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m77_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m77_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m77_ui COMMAND test_m77_ui)

qt_add_executable(test_m78_ui
    test_m78_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m78_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m78_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m78_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m78_ui COMMAND test_m78_ui)

qt_add_executable(test_m82_ui
    test_m82_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m82_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m82_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m82_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m82_ui COMMAND test_m82_ui)

qt_add_executable(test_m83_ui
    test_m83_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m83_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m83_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m83_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m83_ui COMMAND test_m83_ui)

qt_add_executable(test_m84_ui
    test_m84_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m84_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m84_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m84_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m84_ui COMMAND test_m84_ui)

# UI Milestone 81: fullscreen karaoke lyrics (state, seek, a11y, no fetch).
qt_add_executable(test_m81_ui
    test_m81_ui.cpp
    stub_core_bridge.h
)

target_compile_options(test_m81_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m81_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m81_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m81_ui COMMAND test_m81_ui)








# UI Milestone 88: read-only temporary YouTube preview indicator on PlayerBar.
qt_add_executable(test_m88_ui
    test_m88_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m88_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m88_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m88_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m88_ui COMMAND test_m88_ui)

# UI Milestone 89: provenance preservation, availability/origin separation and
# Library Sources & Quality analytics.
qt_add_executable(test_m89_ui
    test_m89_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m89_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m89_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m89_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m89_ui COMMAND test_m89_ui)

# UI Milestone 90: player-bar artwork opens the current album.
qt_add_executable(test_m90_ui
    test_m90_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m90_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m90_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m90_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m90_ui COMMAND test_m90_ui)

# UI Milestone 91: album source inspection coverage, truthful downloadability
# copy, on-demand Inspect Files/Retry Inspect and single-file image detection.
qt_add_executable(test_m91_ui
    test_m91_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m91_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m91_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m91_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m91_ui COMMAND test_m91_ui)

# UI Milestone 92: first-class Debrid download footer action, pre-checked
# auto-download confirmation with session-scoped submit, and truthful
# provider_unsupported copy.
qt_add_executable(test_m92_ui
    test_m92_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m92_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m92_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m92_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m92_ui COMMAND test_m92_ui)

# UI Milestone 95: responsive desktop layout, wrapping view toolbars,
# TrackRow adaptation and non-overflowing PlayerBar.
qt_add_executable(test_m95_ui
    test_m95_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m95_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m95_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m95_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m95_ui COMMAND test_m95_ui)

# UI Milestone 96: JsonListModel.patchItemById, progressive ArtistView streaming
# (discography covers + similar artist portraits) and AlbumView header/cover/availability.
qt_add_executable(test_m96_ui
    test_m96_ui.cpp
    stub_core_bridge.h
    test_keyboard_harness.h
)

target_compile_options(test_m96_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(test_m96_ui PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
    Qt6::Test
)

set_target_properties(test_m96_ui PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

add_test(NAME m96_ui COMMAND test_m96_ui)
