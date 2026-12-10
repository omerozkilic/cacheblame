# Recorded by hack/demo/record.sh. Edit the commands here, not the GIF.
Output docs/assets/demo.gif

Set Shell "bash"
Set FontSize 16
Set Width 1100
Set Height 700
Set Padding 16
Set TypingSpeed 40ms
Set Theme "Dracula"

Hide
Type "export PS1='$ ' && cd project && clear" Enter
Show

Type "# first build: nothing to compare with yet" Enter
Sleep 600ms
Type "cacheblame build --progress=quiet ." Enter
Sleep 25s

Hide
Type "clear && echo '// changed' >> src/main.go && mkdir -p coverage && echo data > coverage/out.txt" Enter
Show
Type "# edit a source file, generate a coverage report, build again" Enter
Sleep 800ms
Type "cacheblame build --progress=quiet ." Enter
Sleep 25s
