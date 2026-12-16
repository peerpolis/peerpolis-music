cmake_minimum_required(VERSION 3.21)

set_property(DIRECTORY APPEND PROPERTY CMAKE_CONFIGURE_DEPENDS "${CMAKE_CURRENT_SOURCE_DIR}/VERSION")
if(NOT EXISTS "${CMAKE_CURRENT_SOURCE_DIR}/VERSION")
    message(FATAL_ERROR "VERSION file not found at ${CMAKE_CURRENT_SOURCE_DIR}/VERSION")
endif()
file(READ "${CMAKE_CURRENT_SOURCE_DIR}/VERSION" _PEERPOLIS_VERSION_RAW)
string(STRIP "${_PEERPOLIS_VERSION_RAW}" PEERPOLIS_VERSION)
if(NOT PEERPOLIS_VERSION MATCHES "^(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)$")
    message(FATAL_ERROR "VERSION must be bare MAJOR.MINOR.PATCH (got '${PEERPOLIS_VERSION}')")
endif()

project(peerpolis-music LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)

include(GNUInstallDirs)

option(BUILD_TESTING "Build Qt/C++ and QML offscreen tests" ON)
option(PEERPOLIS_ENABLE_MPV "Enable optional libmpv audiophile backend when available" ON)
option(PEERPOLIS_RELEASE_BUILD "Build release version without the +dev suffix" OFF)

if(PEERPOLIS_RELEASE_BUILD)
    set(PEERPOLIS_APP_VERSION "${PEERPOLIS_VERSION}")
else()
    set(PEERPOLIS_APP_VERSION "${PEERPOLIS_VERSION}+dev")
endif()

configure_file(
    "${CMAKE_CURRENT_SOURCE_DIR}/ui/cpp/peerpolis_version.h.in"
    "${CMAKE_CURRENT_BINARY_DIR}/generated/peerpolis_version.h"
    @ONLY
)

find_package(Qt6 REQUIRED COMPONENTS
    Core
    Gui
    Qml
    Quick
    QuickControls2
    Multimedia
)

set(PEERPOLIS_HAS_DBUS OFF)
if(UNIX AND NOT APPLE AND NOT ANDROID)
    find_package(Qt6 COMPONENTS DBus QUIET)
    if(Qt6DBus_FOUND)
        set(PEERPOLIS_HAS_DBUS ON)
    endif()
endif()

# UI Milestone 68: the tray uses QSystemTrayIcon/QMenu (Qt Widgets) on the
# Linux desktop executable only. Library and offscreen tests stay on
# QGuiApplication and never link Widgets.
set(PEERPOLIS_HAS_TRAY OFF)
if(UNIX AND NOT APPLE AND NOT ANDROID)
    find_package(Qt6 COMPONENTS Widgets QUIET)
    if(Qt6Widgets_FOUND)
        set(PEERPOLIS_HAS_TRAY ON)
    endif()
endif()

set(PEERPOLIS_HAS_MPV OFF)
if(PEERPOLIS_ENABLE_MPV AND NOT ANDROID)
    find_package(PkgConfig QUIET)
    if(PkgConfig_FOUND)
        pkg_check_modules(MPV QUIET IMPORTED_TARGET mpv)
        if(MPV_FOUND)
            set(PEERPOLIS_HAS_MPV ON)
        endif()
    endif()
endif()

if(BUILD_TESTING AND NOT ANDROID)
    find_package(Qt6 REQUIRED COMPONENTS Test)
endif()

qt_standard_project_setup(REQUIRES 6.5)
if(Qt6_VERSION VERSION_GREATER_EQUAL "6.8.0")
    qt_policy(SET QTP0004 NEW)
endif()

if(ANDROID)
    if(NOT DEFINED CMAKE_ANDROID_ARCH_ABI OR CMAKE_ANDROID_ARCH_ABI STREQUAL "")
        set(_MUSICCORE_ANDROID_ABI "arm64-v8a")
    else()
        set(_MUSICCORE_ANDROID_ABI "${CMAKE_ANDROID_ARCH_ABI}")
    endif()
    set(MUSICCORE_LIB_DIR "${CMAKE_SOURCE_DIR}/build/android/${_MUSICCORE_ANDROID_ABI}")
else()
    set(MUSICCORE_LIB_DIR "${CMAKE_SOURCE_DIR}/build/lib")
endif()

set(MUSICCORE_LIB_PATH "${MUSICCORE_LIB_DIR}/libmusiccore.so")
set(MUSICCORE_HEADER_PATH "${MUSICCORE_LIB_DIR}/libmusiccore.h")

if(NOT EXISTS "${MUSICCORE_LIB_PATH}" OR NOT EXISTS "${MUSICCORE_HEADER_PATH}")
    if(ANDROID)
        message(FATAL_ERROR
            "Android libmusiccore not found in ${MUSICCORE_LIB_DIR}. "
            "Run 'make core-lib-android' before configuring Android CMake."
        )
    else()
        message(FATAL_ERROR
            "libmusiccore not found in ${MUSICCORE_LIB_DIR}. "
            "Run 'make core-lib' before configuring CMake."
        )
    endif()
endif()

add_library(musiccore SHARED IMPORTED GLOBAL)
set_target_properties(musiccore PROPERTIES
    IMPORTED_LOCATION "${MUSICCORE_LIB_PATH}"
    IMPORTED_SONAME "libmusiccore.so"
    INTERFACE_INCLUDE_DIRECTORIES "${MUSICCORE_LIB_DIR}"
)

qt_add_library(peerpolis_music_ui STATIC
    ui/cpp/core_bridge.h
    ui/cpp/core_bridge.cpp
    ui/cpp/offline_scope_store.h
    ui/cpp/audio_backend.h
    ui/cpp/qt_multimedia_backend.h
    ui/cpp/qt_multimedia_backend.cpp
    ui/cpp/audio_controller.h
    ui/cpp/audio_controller.cpp
    ui/cpp/cast_backend.h
    ui/cpp/cast_backend.cpp
    ui/cpp/cast_controller.h
    ui/cpp/cast_controller.cpp
    ui/cpp/tray_controller.h
    ui/cpp/tray_controller.cpp
    ui/cpp/notifier.h
    ui/cpp/notifier.cpp
    ui/cpp/update_checker.h
    ui/cpp/update_checker.cpp
    ui/cpp/crash_handler.h
    ui/cpp/crash_handler.cpp
    ui/cpp/single_instance.h
    ui/cpp/single_instance.cpp
    ui/cpp/desktop_integration.h
    ui/cpp/desktop_integration.cpp
    ui/cpp/platform_accessibility.h
    ui/cpp/platform_accessibility.cpp
)

if(PEERPOLIS_HAS_MPV)
    target_sources(peerpolis_music_ui PRIVATE
        ui/cpp/mpv_backend.h
        ui/cpp/mpv_backend.cpp
    )
    target_compile_definitions(peerpolis_music_ui PUBLIC PEERPOLIS_HAS_MPV=1)
    target_link_libraries(peerpolis_music_ui PUBLIC PkgConfig::MPV)
endif()

if(PEERPOLIS_HAS_DBUS)
    target_sources(peerpolis_music_ui PRIVATE
        ui/cpp/mpris_controller.h
        ui/cpp/mpris_controller.cpp
    )
    target_compile_definitions(peerpolis_music_ui PUBLIC PEERPOLIS_HAS_DBUS=1)
    target_link_libraries(peerpolis_music_ui PUBLIC Qt6::DBus)
endif()

set_source_files_properties(ui/qml/theme/Theme.qml PROPERTIES
    QT_QML_SINGLETON_TYPE TRUE
)

set_source_files_properties(ui/qml/components/ToastService.qml PROPERTIES
    QT_QML_SINGLETON_TYPE TRUE
)

set_source_files_properties(ui/qml/components/Shortcuts.qml PROPERTIES
    QT_QML_SINGLETON_TYPE TRUE
)

set_source_files_properties(ui/qml/components/MenuActions.qml PROPERTIES
    QT_QML_SINGLETON_TYPE TRUE
)

set_source_files_properties(ui/qml/components/SettingsHelp.qml PROPERTIES
    QT_QML_SINGLETON_TYPE TRUE
)

set_source_files_properties(ui/qml/components/HintRegistry.qml PROPERTIES
    QT_QML_SINGLETON_TYPE TRUE
)

set_source_files_properties(ui/qml/theme/IconFont.qml PROPERTIES
    QT_QML_SINGLETON_TYPE TRUE
)

set_source_files_properties(ui/qml/theme/MaterialCodepoints.qml PROPERTIES
    QT_QML_SINGLETON_TYPE TRUE
)

set_source_files_properties(ui/qml/components/FocusContext.qml PROPERTIES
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
        ui/cpp/input_modality.h
        ui/cpp/input_modality.cpp
    QML_FILES
        ui/qml/Main.qml
        ui/qml/theme/Theme.qml
        ui/qml/theme/IconFont.qml
        ui/qml/theme/MaterialCodepoints.qml
        ui/qml/components/Icon.qml
        ui/qml/components/TopBar.qml
        ui/qml/components/Sidebar.qml
        ui/qml/components/SettingsSubSidebar.qml
        ui/qml/components/MediaCard.qml
        ui/qml/components/LibrarySectionCard.qml
        ui/qml/components/OfflineInventoryPanel.qml
        ui/qml/components/LocalFilesSheet.qml
        ui/qml/components/Skeleton.qml
        ui/qml/components/WarmupStatePill.qml
        ui/qml/components/TrackRow.qml
        ui/qml/components/RadioActionButton.qml
        ui/qml/components/NowPlayingScope.qml
        ui/qml/components/ResponsiveMediaGrid.qml
        ui/qml/components/VisibilityBadge.qml
        ui/qml/components/NowPlayingIndicator.qml
        ui/qml/components/HoverToolTip.qml
        ui/qml/components/ContextMenuHelper.qml
        ui/qml/components/Shortcuts.qml
        ui/qml/components/FocusContext.qml
        ui/qml/components/FocusRing.qml
        ui/qml/components/FocusIndicator.qml
        ui/qml/components/KeyboardList.qml
        ui/qml/components/MenuActions.qml
        ui/qml/components/SettingsHelp.qml
        ui/qml/components/HintRegistry.qml
        ui/qml/components/HelpText.qml
        ui/qml/components/OverlayPanel.qml
        ui/qml/components/OfflineDirCard.qml
        ui/qml/components/TrackerRow.qml
        ui/qml/components/TrackerSettingsSection.qml
        ui/qml/components/TransferStatusPopover.qml
        ui/qml/components/TransferDetailSheet.qml
        ui/qml/components/TransferPeerRow.qml
        ui/qml/components/AlbumSourcesDialog.qml
        ui/qml/components/ArchiveDialog.qml
        ui/qml/components/ArchiveSearchSection.qml
        ui/qml/components/AlbumCacheBadge.qml
        ui/qml/components/OfflineDownloadProgress.qml
        ui/qml/components/ToastService.qml
        ui/qml/components/ToastHost.qml
        ui/qml/components/CapabilityNotice.qml
        ui/qml/components/SourcePeerDialog.qml
        ui/qml/components/PlaylistImportDialog.qml
        ui/qml/components/MigrationWizard.qml
        ui/qml/components/MigrationWizardHost.qml
        ui/qml/components/PlaylistDialog.qml
        ui/qml/components/RatingDialog.qml
        ui/qml/components/TagEditDialog.qml
        ui/qml/components/HashtagChip.qml
        ui/qml/components/HashtagChipRow.qml
        ui/qml/components/DuplicateReviewDialog.qml
        ui/qml/components/AboutSection.qml
        ui/qml/components/GlobalShareStateChip.qml
        ui/qml/components/StoragePathCard.qml
        ui/qml/components/PartyBanner.qml
        ui/qml/components/PlayerBar.qml
        ui/qml/components/diagnostics/PortMappingCard.qml
        ui/qml/components/diagnostics/ConnectionTable.qml
        ui/qml/components/diagnostics/TrackerTable.qml
        ui/qml/components/NowPlayingSheet.qml
        ui/qml/components/ContinuitySheet.qml
        ui/qml/components/CastPicker.qml
        ui/qml/components/CastStatusChip.qml
        ui/qml/components/ContinuityPrompt.qml
        ui/qml/components/ContinuityConfirmDialog.qml
        ui/qml/components/RemoteConsentDialog.qml
        ui/qml/components/MiniPlayer.qml
        ui/qml/components/DesktopSettingsSection.qml
        ui/qml/components/UpdateCard.qml
        ui/qml/components/DiagnosticsBundleDialog.qml
        ui/qml/components/CrashReportDialog.qml
        ui/qml/components/DesktopQuitDialog.qml
        ui/qml/components/KeyboardShortcutsDialog.qml
        ui/qml/components/EqualizerDialog.qml
        ui/qml/components/QueuePanel.qml
        ui/qml/components/LyricsPanel.qml
        ui/qml/components/SourcesPanel.qml
        ui/qml/components/DebridCloudSettings.qml
        ui/qml/components/DebridSourceConfigDialog.qml
        ui/qml/components/GroupDiscoveryDialog.qml
        ui/qml/views/HomeView.qml
        ui/qml/views/SearchView.qml
        ui/qml/views/ArtistView.qml
        ui/qml/views/AlbumView.qml
        ui/qml/views/TagView.qml
        ui/qml/views/LibraryView.qml
        ui/qml/views/TransfersView.qml
        ui/qml/views/GroupsView.qml
        ui/qml/views/PartyView.qml
        ui/qml/views/ChannelsView.qml
        ui/qml/views/AddonsView.qml
        ui/qml/views/MusicTasteView.qml
        ui/qml/views/DiagnosticsView.qml
        ui/qml/views/DebugView.qml
        ui/qml/views/FullscreenLyrics.qml
        ui/qml/views/PairingWizard.qml
        ui/qml/views/RecoveryDialog.qml
        ui/qml/views/SettingsView.qml
    RESOURCES
        ui/qml/theme/fonts/MaterialSymbolsRounded.ttf
        ui/qml/theme/fonts/MaterialSymbolsRoundedFilled.ttf
)

target_include_directories(peerpolis_music_ui PUBLIC
    "${CMAKE_SOURCE_DIR}/ui/cpp"
    "${CMAKE_CURRENT_BINARY_DIR}/generated"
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

if(PEERPOLIS_HAS_TRAY)
    target_sources(peerpolis-music PRIVATE
        ui/cpp/tray_presenter_qt.h
        ui/cpp/tray_presenter_qt.cpp
    )
    target_compile_definitions(peerpolis-music PRIVATE PEERPOLIS_HAS_TRAY=1)
    target_link_libraries(peerpolis-music PRIVATE Qt6::Widgets)
endif()

qt_add_resources(peerpolis-music "peerpolis_icons"
    PREFIX "/icons"
    BASE "${CMAKE_SOURCE_DIR}/ui/resources/icons"
    FILES
        "${CMAKE_SOURCE_DIR}/ui/resources/icons/org.peerpolis.music.svg"
)

target_compile_options(peerpolis-music PRIVATE
    -Wall
    -Wextra
)

target_link_libraries(peerpolis-music PRIVATE
    peerpolis_music_ui
    peerpolis_music_uiplugin
)

if(ANDROID)
    set_target_properties(peerpolis-music PROPERTIES
        QT_ANDROID_PACKAGE_SOURCE_DIR "${CMAKE_SOURCE_DIR}/android"
        QT_ANDROID_EXTRA_LIBS "${MUSICCORE_LIB_PATH}"
        QT_ANDROID_MIN_SDK_VERSION 26
        QT_ANDROID_TARGET_SDK_VERSION 35
    )
else()
    if(CMAKE_INSTALL_LIBDIR STREQUAL "lib")
        set(_PEERPOLIS_INSTALL_RPATH "$ORIGIN/../lib")
    else()
        set(_PEERPOLIS_INSTALL_RPATH "$ORIGIN/../${CMAKE_INSTALL_LIBDIR}:$ORIGIN/../lib")
    endif()
    set_target_properties(peerpolis-music PROPERTIES
        BUILD_RPATH "${MUSICCORE_LIB_DIR}"
        INSTALL_RPATH "${_PEERPOLIS_INSTALL_RPATH}"
    )
endif()

if(NOT ANDROID)
    install(TARGETS peerpolis-music
        RUNTIME DESTINATION "${CMAKE_INSTALL_BINDIR}"
    )
    install(FILES "${MUSICCORE_LIB_PATH}"
        DESTINATION "${CMAKE_INSTALL_LIBDIR}"
    )
    if(UNIX AND NOT APPLE)
        install(FILES "${CMAKE_SOURCE_DIR}/packaging/linux/org.peerpolis.music.desktop"
            DESTINATION "${CMAKE_INSTALL_DATADIR}/applications"
        )
        install(FILES "${CMAKE_SOURCE_DIR}/packaging/linux/org.peerpolis.music.metainfo.xml"
            DESTINATION "${CMAKE_INSTALL_DATADIR}/metainfo"
        )
        install(FILES "${CMAKE_SOURCE_DIR}/ui/resources/icons/org.peerpolis.music.svg"
            DESTINATION "${CMAKE_INSTALL_DATADIR}/icons/hicolor/scalable/apps"
        )
    endif()
endif()

if(BUILD_TESTING AND NOT ANDROID)
    enable_testing()
    add_subdirectory(ui/tests)
endif()
