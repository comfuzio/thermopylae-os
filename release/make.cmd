@echo off
rem release/make, from a Windows terminal. Not "bash" alone: that may be another Linux.
"%ProgramFiles%\Git\bin\bash.exe" "%~dp0make" %*
