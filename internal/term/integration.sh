# Mark's shell integration for bash (Git Bash). bash runs it as its --init-file,
# so it first loads what a login shell would; then it tells Mark's terminal the
# folder (OSC 7) and where each prompt and command starts and ends (OSC 133), as
# integration.ps1 does. Without it Mark could not know that a program is running
# and would keep the keyboard for itself.
if [ -z "$__mark_integrated" ]; then
__mark_integrated=1
[ -r /etc/profile ] && . /etc/profile
if [ -r ~/.bash_profile ]; then . ~/.bash_profile
elif [ -r ~/.bash_login ]; then . ~/.bash_login
elif [ -r ~/.profile ]; then . ~/.profile
fi

# Git Bash runs node, python, php… through winpty, for windows without a real
# console. Here there is one, and winpty drops what programs ask the terminal
# (pastes, colors, the mouse).
for __mark_a in "${!BASH_ALIASES[@]}"; do
	[[ ${BASH_ALIASES[$__mark_a]} == "winpty $__mark_a"* ]] && unalias "$__mark_a"
done

__mark_ran=
__mark_url() { # the folder as a Windows path, percent-encoded byte by byte
	local LC_ALL=C s c i out=
	s=$(cygpath -m "$PWD" 2>/dev/null) || s=$PWD
	if [[ $s =~ ^[A-Za-z0-9/:._~-]*$ ]]; then __mark_u=$s; return; fi
	for ((i = 0; i < ${#s}; i++)); do
		c=${s:i:1}
		case $c in
			[A-Za-z0-9/:._~-]) out+=$c ;;
			*) printf -v c '%%%02X' "$(($(printf '%d' "'$c") & 255))"; out+=$c ;;
		esac
	done
	__mark_u=$out
}
__mark_precmd() {
	local code=$?
	[ -n "$__mark_ran" ] && printf '\e]133;D;%s\a' "$code"
	__mark_ran=
	if [ "$PWD" != "$__mark_pwd" ]; then __mark_pwd=$PWD; __mark_url; fi
	printf '\e]7;file://localhost/%s\a' "$__mark_u"
	local acct=$CLAUDE_ACCOUNT
	[ -z "$acct" ] && [ -n "$CLAUDE_CONFIG_DIR" ] && { acct=${CLAUDE_CONFIG_DIR##*[/\\]}; acct=${acct#.claude}; acct=${acct#-}; }
	printf '\e]1337;MarkAccount=%s;%s\a' "$acct" "$CLAUDE_CONFIG_DIR"
	return $code
}
# Yours run first and last as they did; the exit code goes through.
if [[ "$(declare -p PROMPT_COMMAND 2>/dev/null)" == "declare -a"* ]]; then
	PROMPT_COMMAND=(__mark_precmd "${PROMPT_COMMAND[@]}")
else
	PROMPT_COMMAND="__mark_precmd${PROMPT_COMMAND:+; $PROMPT_COMMAND}"
fi
if [ "$MARK_BLOCKS" = 1 ]; then
	PS1='\[\e]133;A\a\e[38;5;245m\]\w\[\e[0m\]\n\[\e]133;B\a\]'
else
	PS1='\[\e]133;A\a\]'"$PS1"'\[\e]133;B\a\]'
fi
# PS0 is printed once the line is read, before it runs.
PS0='\e]133;C\a'"$PS0"'${__mark_none[__mark_ran=1]}'
fi

# Mark presses Ctrl+^ after changing the console's size: bash takes in the new
# size at the next key, and that key is lost. It does nothing you can see.
bind '"\C-^": set-mark' 2>/dev/null
