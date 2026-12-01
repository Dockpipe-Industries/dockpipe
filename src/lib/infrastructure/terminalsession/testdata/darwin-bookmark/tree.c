#include <stdio.h>
#include <sys/types.h>
#include <unistd.h>

static void run_child(const char *name, int detach)
{
    if (detach && setsid() < 0) {
        perror("setsid");
        _exit(3);
    }

    alarm(12);
    dprintf(STDOUT_FILENO, "%s %d %d\n", name, getpid(), getsid(0));
    char byte;
    (void)read(STDIN_FILENO, &byte, 1);
    _exit(0);
}

int main(void)
{
    pid_t ordinary = fork();
    if (ordinary < 0)
        return 1;
    if (ordinary == 0)
        run_child("ordinary", 0);

    pid_t detached = fork();
    if (detached < 0)
        return 1;
    if (detached == 0)
        run_child("detached", 1);

    alarm(12);
    char byte;
    (void)read(STDIN_FILENO, &byte, 1);
    return 0;
}
