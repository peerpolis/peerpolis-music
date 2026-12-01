cmake_minimum_required(VERSION 3.21)

project(peerpolis-music VERSION 0.3.0 LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)

option(BUILD_TESTING "Build Qt/C++ and QML offscreen tests" ON)

find_package(Qt6 REQUIRED COMPONENTS
    Core
    Gui
    Qml
    Quick
    QuickControls2
    Multimedia
)

if(BUILD_TESTING)
    find_package(Qt6 REQUIRED COMPONENTS Test)
endif()

qt_standard_project_setup(REQUIRES 6.5)
if(Qt6_VERSION VERSION_GREATER_EQUAL "6.8.0")
    qt_policy(SET QTP0004 NEW)
endif()

set(MUSICCORE_LIB_DIR "${CMAKE_SOURCE_DIR}/build/lib")
set(MUSICCORE_LIB_PATH "${MUSICCORE_LIB_DIR}/libmusiccore.so")
set(MUSICCORE_HEADER_PATH "${MUSICCORE_LIB_DIR}/libmusiccore.h")

if(NOT EXISTS "${MUSICCORE_LIB_PATH}" OR NOT EXISTS "${MUSICCORE_HEADER_PATH}")
    message(FATAL_ERROR
        "libmusiccore not found in ${MUSICCORE_LIB_DIR}. "
        "Run 'make core-lib' before configuring CMake."
    )
endif()

add_library(musiccore SHARED IMPORTED GLOBAL)
set_target_properties(musiccore PROPERTIES
    IMPORTED_LOCATION "${MUSICCORE_LIB_PATH}"
    INTERFACE_INCLUDE_DIRECTORIES "${MUSICCORE_LIB_DIR}"
)

qt_add_library(peerpolis_music_ui STATIC
    ui/cpp/core_bridge.h
    ui/cpp/core_bridge.cpp
    ui/cpp/audio_controller.h
    ui/cpp/audio_controller.cpp
)

set_source_files_properties(ui/qml/theme/Theme.qml PROPERTIES
    QT_QML_SINGLETON_TYPE TRUE
)

qt_add_qml_module(peerpolis_music_ui
    URI PeerPolis.Music
    VERSION 1.0
    RESOURCE_PREFIX /qt/qml
    OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}/PeerPolis/Music"
    SOURCES
        ui/cpp/json_list_model.h
        ui/cpp/json_list_model.cpp
    QML_FILES
        ui/qml/Main.qml
        ui/qml/theme/Theme.qml
        ui/qml/components/TopBar.qml
        ui/qml/components/Sidebar.qml
        ui/qml/components/MediaCard.qml
        ui/qml/components/TrackRow.qml
        ui/qml/components/VisibilityBadge.qml
        ui/qml/components/PlayerBar.qml
        ui/qml/components/QueuePanel.qml
        ui/qml/components/LyricsPanel.qml
        ui/qml/components/SourcesPanel.qml
        ui/qml/views/HomeView.qml
        ui/qml/views/SearchView.qml
        ui/qml/views/ArtistView.qml
        ui/qml/views/AlbumView.qml
        ui/qml/views/LibraryView.qml
        ui/qml/views/GroupsView.qml
        ui/qml/views/ChannelsView.qml
        ui/qml/views/AddonsView.qml
        ui/qml/views/SettingsView.qml
)

target_include_directories(peerpolis_music_ui PUBLIC
    "${CMAKE_SOURCE_DIR}/ui/cpp"
)

target_compile_options(peerpolis_music_ui PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(peerpolis_music_ui PUBLIC
    Qt6::Core
    Qt6::Gui
    Qt6::Qml
    Qt6::Quick
    Qt6::QuickControls2
    Qt6::Multimedia
    musiccore
)

qt_add_executable(peerpolis-music
    ui/cpp/main.cpp
)

target_compile_options(peerpolis-music PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(peerpolis-music PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
)

set_target_properties(peerpolis-music PROPERTIES
    BUILD_RPATH "${MUSICCORE_LIB_DIR}"
)

if(BUILD_TESTING)
    enable_testing()
    add_subdirectory(ui/tests)
endif()
