pub mod download;
pub mod general;
pub mod group;
pub mod media;
pub mod minigame;
pub mod misc;

use crate::core::Handler;
use crate::database::Database;

pub fn register_all(handler: &Handler, db: &Database) {
    download::register(handler);
    general::register(handler);
    group::register(handler, db);
    media::register(handler);
    // minigame::register(handler); // optional, disabled by default matching Go
    misc::register(handler);
}
