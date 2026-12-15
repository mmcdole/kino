# Record against a sample library with Movies first and Shōgun in TV Shows.
Output demo.gif
Require kino
Set Shell "bash"
Set FontFamily "Menlo"
Set FontSize 20
Set Width 1280
Set Height 720
Set Padding 16
Set LineHeight 1.1
Set Framerate 15
Set Theme {"background":"#1D1F21","foreground":"#E6E6E6","cursor":"#E5A00D"}

# Start and end on the same film for a seamless loop.
Hide
Type@5ms "unset NO_COLOR; export CLICOLOR_FORCE=1 COLORTERM=truecolor TERM=xterm-256color"
Enter
Type "kino"
Enter
Sleep 1s
Enter
Sleep 600ms
Type "i"
Sleep 300ms
Show
Sleep 2s

# Browse movies and filter the current column.
Down
Sleep 1s
Down
Sleep 2s
Type "/"
Sleep 300ms
Type@230ms "blade"
Sleep 700ms
Enter
Sleep 600ms
Down
Sleep 1.5s
Escape
Sleep 900ms

# Search across libraries without typing the macron.
Type "f"
Sleep 500ms
Type@250ms "shogun"
Sleep 1.5s
Enter
Sleep 1s
Enter
Sleep 1s
Down@450ms 2
Sleep 1.6s
Type "i"
Sleep 2s
Type "i"
Sleep 500ms

# Return to Movies.
Type "hhh"
Sleep 700ms
Up
Sleep 500ms
Enter
Sleep 800ms
