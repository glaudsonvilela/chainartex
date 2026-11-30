// SPDX-License-Identifier: MIT
pragma solidity 0.8.20;
contract Subject {
 address public owner;
 uint256 public rate;
 constructor() { owner=msg.sender; rate=100; }
 function setRate(uint256 value) external {
 require(msg.sender==owner, "owner");
 require(value<=10000, "range");
 rate=value;
 }
}
