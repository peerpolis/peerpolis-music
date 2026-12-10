import QtQuick
import PeerPolis.Music

// UI Milestone 61: one-release compatibility alias for the former Downloads view.
//
// The surface is now TransfersView; the alias keeps existing deep links, internal
// component loads and the Downloads shortcuts working while they migrate.
TransfersView {}
