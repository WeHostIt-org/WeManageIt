fn main() {
    // The .slint files stay with the app (app/ui); this crate only compiles
    // them, so a change to the app's Rust code does not recompile the UI.
    slint_build::compile("../../app/ui/app.slint").expect("compile the Slint UI");
}
