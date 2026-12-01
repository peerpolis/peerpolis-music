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
